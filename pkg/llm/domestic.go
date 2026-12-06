// pkg/llm/domestic.go — Chinese domestic compliant LLM provider clients:
//   - Volcengine Ark / Doubao (火山方舟 / 豆包): https://ark.cn-beijing.volces.com/api/v3
//   - SiliconFlow (硅基流动): https://api.siliconflow.cn/v1
package llm

import "context"

const (
	doubaoDefaultBase      = "https://ark.cn-beijing.volces.com/api/v3"
	siliconFlowDefaultBase = "https://api.siliconflow.cn/v1"
)

// DoubaoClient implements Client for ByteDance Volcengine Ark (火山方舟/豆包).
type DoubaoClient struct {
	openAIBase
}

func NewDoubaoClient(baseURL string) *DoubaoClient {
	if baseURL == "" {
		baseURL = doubaoDefaultBase
	}
	return &DoubaoClient{openAIBase: newOpenAIBase(baseURL, nil)}
}

func (c *DoubaoClient) Stream(ctx context.Context, req *ChatRequest) (<-chan StreamEvent, error) {
	return c.stream(ctx, req)
}

// SiliconFlowClient implements Client for SiliconFlow (硅基流动).
type SiliconFlowClient struct {
	openAIBase
}

func NewSiliconFlowClient(baseURL string) *SiliconFlowClient {
	if baseURL == "" {
		baseURL = siliconFlowDefaultBase
	}
	return &SiliconFlowClient{openAIBase: newOpenAIBase(baseURL, nil)}
}

func (c *SiliconFlowClient) Stream(ctx context.Context, req *ChatRequest) (<-chan StreamEvent, error) {
	return c.stream(ctx, req)
}
