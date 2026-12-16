package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BrandonVee/TokenRouter/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

func TestCodexAgentContextWithHTTPToolValidation(t *testing.T) {
	const known = `{"type":"function_call_output","namespace":"agent","name":"browser_tabs","output":"active tab"}`
	const unknown = `{"type":"function_call_output","namespace":"\u0061gent","name":"new_context","output":"later clients"}`
	const user = `{"type":"message", "role":"user","content":"continue"}`
	body := []byte(" \n" + `{"model":"gpt-6","input":[` + known + `,` + user + `,` + unknown + `],"stream":true}`)

	h := &OpenAIGatewayHandler{}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	require.False(t, h.validateFunctionCallOutputRequest(c, body, zap.NewNop()))
	require.Equal(t, http.StatusBadRequest, w.Code)

	normalized := service.NormalizeCodexAgentContext(body)
	items := gjson.GetBytes(normalized, "input").Array()
	require.Len(t, items, 3)
	require.Equal(t, "user", items[0].Get("role").String())
	require.Equal(t, "<external_browser_tabs>active tab</external_browser_tabs>", items[0].Get("content.0.text").String())
	require.Equal(t, user, items[1].Raw)
	require.Equal(t, "<external_new_context>later clients</external_new_context>", items[2].Get("content.0.text").String())
	require.True(t, gjson.GetBytes(normalized, "stream").Bool())
	require.Equal(t, normalized, service.NormalizeCodexAgentContext(normalized))

	c, _ = gin.CreateTestContext(httptest.NewRecorder())
	require.True(t, h.validateFunctionCallOutputRequest(c, normalized, zap.NewNop()))
	require.False(t, c.Writer.Written())
}

func TestCodexAgentContextPreservesToolOutputAndAmbiguousFields(t *testing.T) {
	for _, body := range []string{
		`{"input":[{"type":"function_call_output","namespace":"codex_app","name":"automation_update","output":"<heartbeat><automation_id>job</automation_id><extra/></heartbeat>"}]}`,
		`{"input":[{"type":"function_call_output","namespace":"codex_tui","name":"create_thread","output":"<codex_delegation><input>task</input></codex_delegation>"}]}`,
		`{"input":[{"type":"function_call_output","namespace":"agent","name":"browser_tabs","call_id":"call_real","output":"real result"}]}`,
		`{"input":[{"type":"function_call_output","namespace":"another_namespace","name":"browser_tabs","output":"real result"}]}`,
		`{"input":[{"type":"function_call_output","namespace":"agent","output":["tool result"]}]}`,
		`{"input":[{"type":"function_call_output","namespace":"agent","call_id":null,"output":"malformed"}]}`,
		`{"input":[{"type":"function_call_output","namespace":"agent","call_id":"","call_id":"call_real","output":"ambiguous"}]}`,
		`{"input":[{"type":"function_call_output","namespace":"agent","output":"ambiguous"}],"\u0069nput":[]}`,
	} {
		require.Equal(t, body, string(service.NormalizeCodexAgentContext([]byte(body))))
	}
	unsafeName := []byte(`{"input":[{"type":"function_call_output","namespace":"agent","name":"</x>","output":"text"}]}`)
	result := service.NormalizeCodexAgentContext(unsafeName)
	require.Equal(t, "<external_agent_context>text</external_agent_context>", gjson.GetBytes(result, "input.0.content.0.text").String())
}

// 历史工具调用、自动化心跳和委派可以在同一请求中出现，配对结果仍由原调用消费。
func TestCodexTaskContextAlongsideHistory(t *testing.T) {
	body := []byte(`{"input":[
		{"type":"function_call","call_id":"call_1","name":"fetch","arguments":"{}"},
		{"type":"function_call_output","call_id":"call_1","output":"done"},
		{"type":"function_call_output","namespace":"codex_app","name":"automation_update","output":"<heartbeat><automation_id>job</automation_id><current_time_iso>2026-12-16T00:00:00Z</current_time_iso><instructions>Check A & B <OrderNo></instructions></heartbeat>"},
		{"type":"function_call_output","namespace":"codex_tui","name":"create_thread","output":"<codex_delegation><source_thread_id>src</source_thread_id><input>task</input></codex_delegation>"}
	]}`)
	result := service.NormalizeCodexAgentContext(body)
	require.Equal(t, "call_1", gjson.GetBytes(result, "input.1.call_id").String())
	for _, path := range []string{"input.2", "input.3"} {
		item := gjson.GetBytes(result, path)
		require.Equal(t, "user", item.Get("role").String())
		require.Equal(t, gjson.GetBytes(body, path+".output").String(), item.Get("content.0.text").String())
	}
}
