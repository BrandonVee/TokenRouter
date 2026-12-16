package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

var (
	codexAgentTagName = regexp.MustCompile(`^[A-Za-z0-9_]{1,128}$`)
	codexPagePart     = regexp.MustCompile(`^codex_apps_selected_page_part_([1-9][0-9]*)_of_([1-9][0-9]*)$`)
)

// NormalizeCodexAgentContext 将 Codex Desktop 自动附带的外部上下文恢复为普通用户消息。
// 只替换匹配的 input 项，保留其它历史、配对工具结果和请求字段的原始字节。
func NormalizeCodexAgentContext(body []byte) []byte {
	if !bytes.Contains(body, []byte("function_call_output")) && !bytes.Contains(body, []byte(`\u`)) {
		return body
	}
	root := parseRawJSONView(body)
	input := root.Get("input")
	if !input.IsArray() {
		return body
	}

	var rewritten []byte
	last := 0
	input.ForEach(func(_, item gjson.Result) bool {
		text, ok := codexAgentContextText(item)
		if !ok {
			return true
		}
		if rewritten == nil {
			// 重复的 input 在不同 JSON 解码器里的结果不同，交还原有校验。
			if !hasUniqueCodexJSONMembers(root, "input") {
				return false
			}
			rewritten = make([]byte, 0, len(body))
		}
		start := item.Index
		rewritten = append(rewritten, body[last:start]...)
		rewritten = append(rewritten, `{"type":"message","role":"user","content":[{"type":"input_text","text":`...)
		encodedText, _ := json.Marshal(text) // 编码字符串不会失败，也能保留 JSON 控制字符语义。
		rewritten = append(rewritten, encodedText...)
		rewritten = append(rewritten, `}]}`...)
		last = start + len(item.Raw)
		return true
	})
	if rewritten == nil {
		return body
	}
	return append(rewritten, body[last:]...)
}

// codexAgentContextText 按 namespace 和 call_id 识别上下文，并限制标签名的字符范围。
func codexAgentContextText(item gjson.Result) (string, bool) {
	if !item.IsObject() || item.Get("type").Str != "function_call_output" {
		return "", false
	}
	callID := item.Get("call_id")
	if callID.Exists() && (callID.Type != gjson.String || strings.TrimSpace(callID.String()) != "") {
		return "", false
	}
	output := item.Get("output")
	if output.Type != gjson.String {
		return "", false
	}
	if !hasUniqueCodexJSONMembers(item, "type", "namespace", "call_id", "name", "output") {
		return "", false
	}
	name, text := item.Get("name").Str, output.Str
	if namespace := item.Get("namespace").Str; namespace != "agent" {
		// 委派与定时任务自带完整信封，保持原文；其它命名空间仍按工具结果校验。
		return text, validCodexTaskContext(namespace, name, text)
	}
	part := codexPagePart.FindStringSubmatch(name)
	switch {
	case name == "codex_apps_open_page":
		if !validCodexAgentPageSnapshot(text) {
			return "", false
		}
		text = "\n" + text + "\n"
	case len(part) != 0:
		number, numberErr := strconv.Atoi(part[1])
		total, totalErr := strconv.Atoi(part[2])
		header, snapshot, ok := strings.Cut(text, "\n")
		if numberErr != nil || totalErr != nil || number > total || !ok ||
			strings.TrimSuffix(header, "\r") != fmt.Sprintf("Companion Page snapshot part %d of %d:", number, total) ||
			strings.TrimSpace(snapshot) == "" || (total == 1 && !validCodexAgentPageSnapshot(snapshot)) {
			return "", false
		}
		text = "\n" + text + "\n"
	case name == "proposed_plan":
		if text == "" {
			return "", false
		}
	case name == "browser_info" || name == "browser_tabs" || name == "terminal_info" ||
		name == "goal_objective" || name == "untrusted_context" || name == "ide_context":
		if strings.TrimSpace(text) == "" {
			return "", false
		}
	case !codexAgentTagName.MatchString(name):
		name = "agent_context"
	}
	tag := "external_" + name
	return "<" + tag + ">" + text + "</" + tag + ">", true
}

// validCodexAgentPageSnapshot 检查单页快照的页面标识，多段快照允许在 JSON 中间切分。
func validCodexAgentPageSnapshot(text string) bool {
	if !gjson.Valid(text) {
		return false
	}
	snapshot := gjson.Parse(text)
	pageID := snapshot.Get("page_id")
	return snapshot.IsObject() && hasUniqueCodexJSONMembers(snapshot, "page_id") && pageID.Exists() &&
		(pageID.Type == gjson.Null || (pageID.Type == gjson.String && strings.TrimSpace(pageID.Str) != ""))
}

// hasUniqueCodexJSONMembers 允许可选字段缺失，但拒绝含义不明确的重复成员。
func hasUniqueCodexJSONMembers(object gjson.Result, names ...string) bool {
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		seen[name] = false
	}
	unique := true
	object.ForEach(func(key, _ gjson.Result) bool {
		if alreadySeen, tracked := seen[key.Str]; tracked {
			unique = !alreadySeen
			seen[key.Str] = true
		}
		return unique
	})
	return unique
}
