//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BrandonVee/TokenRouter/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAINonStreamingJSONWithEventStreamHeaderKeepsUsage(t *testing.T) {
	for _, mode := range []string{"managed", "passthrough"} {
		t.Run(mode, func(t *testing.T) {
			const body = `{"id":"resp_example","model":"gpt-6","output":[],"usage":{"input_tokens":11,"output_tokens":22}}`
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			account := &Account{ID: 1, Type: AccountTypeAPIKey, Platform: PlatformOpenAI}
			var usage *OpenAIUsage
			if mode == "passthrough" {
				result, err := svc.handleNonStreamingResponsePassthrough(c.Request.Context(), resp, c, account, "gpt-6", "gpt-6")
				require.NoError(t, err)
				usage = result.usage
			} else {
				result, err := svc.handleNonStreamingResponse(c.Request.Context(), resp, c, account, "gpt-6", "gpt-6")
				require.NoError(t, err)
				usage = result.usage
			}
			require.Equal(t, 11, usage.InputTokens)
			require.Equal(t, 22, usage.OutputTokens)
			require.Equal(t, "application/json", w.Header().Get("Content-Type"))
			require.JSONEq(t, body, w.Body.String())
		})
	}
}

// panicOnOpenAISSERead 模拟读取协程异常，覆盖 handler 的 recover 无法到达的路径。
type panicOnOpenAISSERead struct{}

func (panicOnOpenAISSERead) Read([]byte) (int, error) {
	panic("SSE read failed")
}

func TestOpenAIAsyncSSEReaderPanicIsLocalError(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(panicOnOpenAISSERead{})}
	svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 1}}}
	account := &Account{ID: 1, Type: AccountTypeAPIKey, Platform: PlatformOpenAI}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-6", "gpt-6")
	require.ErrorIs(t, err, errOpenAISSEReaderPanic)
	require.Empty(t, w.Body.String())
}

// TestOpenAIResponsesEmptyCompletedFailsOver 验证标准流和透传流都会在写出前切换空终态账号。
func TestOpenAIResponsesEmptyCompletedFailsOver(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, passthrough := range []bool{false, true} {
		name := "managed"
		if passthrough {
			name = "passthrough"
		}
		t.Run(name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Header: http.Header{
					"Content-Type": []string{"text/event-stream"},
					"X-Request-Id": []string{"rid-empty-completed"},
				},
				Body: io.NopCloser(strings.NewReader(
					"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_empty\",\"status\":\"in_progress\"}}\n\n" +
						"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_empty\",\"status\":\"completed\"}}\n\n",
				)),
			}}
			svc := newOpenAIImageGenerationControlTestService(upstream)
			c, recorder := newOpenAIImageGenerationControlTestContext(true, "codex_cli_rs/0.144.1")
			account := newOpenAIImageGenerationControlTestAccount()
			account.Extra = map[string]any{"openai_passthrough": passthrough}

			result, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.6-sol","stream":true,"input":"continue"}`))

			require.Nil(t, result)
			var failoverErr *UpstreamFailoverError
			require.ErrorAs(t, err, &failoverErr)
			require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
			require.True(t, IsOpenAISilentRefusalErrorBody(failoverErr.ResponseBody))
			require.Equal(t, "rid-empty-completed", failoverErr.ResponseHeaders.Get("x-request-id"))
			require.Empty(t, recorder.Body.String(), "空成功流不能写给客户端")
		})
	}
}

// TestOpenAIResponsesEmptyCompletedExemptions 锁定有输出、有用量或有输出项的合法终态。
func TestOpenAIResponsesEmptyCompletedExemptions(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		body string
	}{
		{
			name: "semantic output",
			body: "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_output\"}}\n\n" +
				"data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_output\",\"status\":\"completed\"}}\n\n",
		},
		{
			name: "terminal usage",
			body: "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_usage\"}}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_usage\",\"status\":\"completed\",\"usage\":{\"input_tokens\":3,\"output_tokens\":0,\"total_tokens\":3}}}\n\n",
		},
		{
			name: "terminal output item",
			body: "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_item\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"content\":[]}]}}\n\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, passthrough := range []bool{false, true} {
				upstream := &httpUpstreamRecorder{resp: &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader(tt.body)),
				}}
				svc := newOpenAIImageGenerationControlTestService(upstream)
				c, recorder := newOpenAIImageGenerationControlTestContext(true, "codex_cli_rs/0.144.1")
				account := newOpenAIImageGenerationControlTestAccount()
				account.Extra = map[string]any{"openai_passthrough": passthrough}

				result, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.6-sol","stream":true,"input":"continue"}`))

				require.NoError(t, err, "passthrough=%v", passthrough)
				require.NotNil(t, result)
				require.NotEmpty(t, recorder.Body.String())
			}
		})
	}
}

// TestOpenAIResponsesCompletedEventIsEmpty 覆盖空终态辅助判定的字段边界。
func TestOpenAIResponsesCompletedEventIsEmpty(t *testing.T) {
	tests := []struct {
		name  string
		data  string
		usage *OpenAIUsage
		want  bool
	}{
		{name: "bare completed", data: `{"type":"response.completed"}`, want: true},
		{name: "empty output", data: `{"type":"response.completed","response":{"output":[]}}`, want: true},
		{name: "usage", data: `{"type":"response.completed","response":{"usage":{"input_tokens":1}}}`},
		{name: "error", data: `{"type":"response.completed","response":{"error":{"code":"x"}}}`},
		{name: "output item", data: `{"type":"response.completed","response":{"output":[{"type":"message"}]}}`},
		{name: "reasoning with usage", data: `{"type":"response.completed","response":{"error":null,"output":[{"type":"reasoning","summary":[]}],"usage":{"input_tokens":1,"output_tokens":2}}}`, want: true},
		{name: "reasoning plus tool", data: `{"type":"response.completed","output":[{"type":"reasoning"},{"type":"function_call"}]}`},
		{name: "accumulated usage", data: `{"type":"response.completed"}`, usage: &OpenAIUsage{InputTokens: 1}},
		{name: "invalid json", data: `{"type":`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, openAIResponsesCompletedEventIsEmpty([]byte(tt.data), tt.usage))
		})
	}
}
