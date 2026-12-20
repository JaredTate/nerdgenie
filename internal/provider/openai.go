// The wire shapes in this file, and the way the streamed tool calls are put back
// together, were read from Prime Agent's chat-completions provider at
// ~/Code/prime-agent/packages/ai/src/providers/openai-completions.ts. That file
// reads the stream through the vendor's software development kit; this is Go
// over net/http, so that the harness owns the parser it fuzzes.

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// failedToolResultPrefix is put in front of a tool result that failed. This API
// has no field for it, unlike the Messages API, and a model that cannot tell a
// failure from a result will act on the failure as though it worked.
const failedToolResultPrefix = "This tool call failed.\n"

// openAIModel is one model reached through the OpenAI-compatible Chat
// Completions API at a base address, which covers OpenAI itself, the
// llama-server daemon, LM Studio, Ollama, and every cloud gateway.
type openAIModel struct {
	alias   contract.ModelAlias
	options Options
	// contextLength is the window the model really has, which is the configured
	// one unless a local server reported a smaller one at construction.
	contextLength int
	// takesTheThinkingHint says the server is on this machine (a loopback
	// address), so it is the local daemon and is told in its chat template
	// whether to think. It is read from the address, not the probe, so the
	// thinking-off default holds even if the daemon was not up at startup.
	takesTheThinkingHint bool
}

// newOpenAIModel returns the model an OpenAI-compatible alias names, probing a
// local server once for its real window and for whether it understands being
// told in its chat template whether to think.
func newOpenAIModel(alias contract.ModelAlias, options Options) (*openAIModel, error) {
	if alias.BaseAddress == "" {
		return nil, fmt.Errorf("the model alias %q names no base address, so add the address of the server, such as %q",
			alias.Name, "http://127.0.0.1:19091/v1")
	}
	model := &openAIModel{alias: alias, options: options, contextLength: alias.ContextLength}
	// A loopback server is the local daemon, told in its chat template whether
	// to think, whether or not it answered the probe: the thinking-off default
	// must not depend on the daemon being up when the harness started.
	model.takesTheThinkingHint = isLoopbackBaseAddress(alias.BaseAddress)
	found, answered := probeLocalServer(alias.BaseAddress)
	if !answered {
		return model, nil
	}
	if found.contextLength > 0 && found.contextLength < alias.ContextLength {
		options.note("the server at %s holds %d tokens, not the %d in config.toml, so the smaller window is used",
			alias.BaseAddress, found.contextLength, alias.ContextLength)
		model.contextLength = found.contextLength
	}
	return model, nil
}

// Name is the alias the user gave this model.
func (model *openAIModel) Name() string { return model.alias.Name }

// ContextLength is how many tokens the model holds on one call.
func (model *openAIModel) ContextLength() int { return model.contextLength }

// Send makes one call and streams the reply back.
func (model *openAIModel) Send(ctx context.Context, request contract.Request,
	onDelta func(delta string)) (contract.Reply, error) {
	shaped, err := model.buildBody(request)
	if err != nil {
		return contract.Reply{}, err
	}
	body, err := json.Marshal(shaped)
	if err != nil {
		return contract.Reply{}, fmt.Errorf("the request to the model %q could not be written as JSON: %w", model.alias.Name, err)
	}
	header := http.Header{}
	header.Set("content-type", "application/json")
	if model.options.APIKey != "" {
		header.Set("Authorization", "Bearer "+model.options.APIKey)
	}

	stream, err := openStreamedCall(ctx, model.options, model.alias.Name, model.address(), header, body)
	if err != nil && shaped.ReasoningEffort != "" {
		if fallback, ok := fallbackReasoningEffort(shaped.ReasoningEffort, err.Error()); ok {
			shaped.ReasoningEffort = fallback
			retryBody, marshalErr := json.Marshal(shaped)
			if marshalErr == nil {
				stream, err = openStreamedCall(ctx, model.options, model.alias.Name, model.address(), header, retryBody)
			}
		}
	}
	if err != nil {
		return contract.Reply{}, err
	}
	defer stream.finish()
	return readOpenAIStream(stream, model.alias.Name, model.options, onDelta)
}

// fallbackReasoningEffort inspects a 400 refusal mentioning reasoning_effort
// and chooses either the closest level advertised by the server's chat template
// or "" (omitting the field so enable_thinking and reasoning_budget_tokens take
// over). Returns ok=false when the error is unrelated to reasoning_effort.
func fallbackReasoningEffort(rejected, errText string) (string, bool) {
	lower := strings.ToLower(errText)
	if !strings.Contains(lower, "status 400") || !strings.Contains(lower, "reasoning_effort") {
		return "", false
	}
	supported := supportedReasoningLevels(lower)
	preferences := map[string][]string{
		string(contract.ThinkMedium): {string(contract.ThinkLow), string(contract.ThinkHigh)},
		string(contract.ThinkMax):    {string(contract.ThinkXHigh), string(contract.ThinkHigh), string(contract.ThinkMedium), string(contract.ThinkLow)},
		string(contract.ThinkXHigh):  {string(contract.ThinkHigh), string(contract.ThinkMedium), string(contract.ThinkLow)},
		string(contract.ThinkHigh):   {string(contract.ThinkMedium), string(contract.ThinkLow)},
		string(contract.ThinkLow):    {string(contract.ThinkMedium), string(contract.ThinkHigh)},
	}
	for _, candidate := range preferences[strings.ToLower(rejected)] {
		if supported[candidate] {
			return candidate, true
		}
	}
	return "", true
}

// supportedReasoningLevels parses a "supported levels: a, b, c" clause out of a
// lowercased server error message into a lookup set.
func supportedReasoningLevels(lowerErr string) map[string]bool {
	levels := map[string]bool{}
	const marker = "supported levels:"
	idx := strings.Index(lowerErr, marker)
	if idx < 0 {
		return levels
	}
	rest := lowerErr[idx+len(marker):]
	if end := strings.IndexAny(rest, "\"}\n"); end >= 0 {
		rest = rest[:end]
	}
	for _, field := range strings.FieldsFunc(rest, func(ch rune) bool {
		return ch == ',' || ch == ' ' || ch == '\t' || ch == '\''
	}) {
		if field != "" {
			levels[field] = true
		}
	}
	return levels
}

// address is where the Chat Completions API lives for this alias. The base
// address already ends in the version folder, so only the method is added.
func (model *openAIModel) address() string {
	return strings.TrimSuffix(model.alias.BaseAddress, "/") + "/chat/completions"
}

// buildBody turns one harness request into the body the API reads. There are no
// cache markers here: OpenAI and llama-server both reuse a prompt's prefix on
// their own, so a boundary has no form to take on this wire.
func (model *openAIModel) buildBody(request contract.Request) (openAIBody, error) {
	outputTokens, err := outputTokensFor(request, model.alias.Name)
	if err != nil {
		return openAIBody{}, err
	}
	level := thinkFor(request, model.alias)
	effort := level
	if model.takesTheThinkingHint {
		// Keep reasoning_effort at the uncapped session/alias level on local
		// llama-server so token #5 of Qwen4's prompt stays identical across
		// working and tools-off calls; ThinkCap bounds ReasoningBudgetTokens.
		effort = thinkUncapped(request, model.alias)
	}
	if err := CheckThink(model.alias, effort); err != nil {
		return openAIBody{}, err
	}
	body := openAIBody{
		Model:               model.alias.ModelName,
		Messages:            openAIMessages(request, model.takesTheThinkingHint),
		Stream:              true,
		StreamOptions:       openAIStreamOptions{IncludeUsage: true},
		Tools:               openAITools(request),
		MaxCompletionTokens: outputTokens,
	}
	if request.ToolsOff && len(body.Tools) > 0 {
		body.ToolChoice = "none"
	}
	if asksForThinking(effort) {
		body.ReasoningEffort = string(effort)
	}
	if model.takesTheThinkingHint {
		body.ChatTemplateKwargs = map[string]any{"enable_thinking": asksForThinking(effort)}
		if asksForThinking(effort) {
			body.ReasoningBudgetTokens = localReasoningBudget(level, outputTokens)
		}
	}
	return body, nil
}

// localReasoningBudget picks a thinking-token cap for a local llama-server from
// the effective think level, reserving at least 8192 output tokens on large
// output caps (or half on smaller caps) so tool calls and file writes never get
// truncated after thinking.
func localReasoningBudget(level contract.Think, outputTokens int) int {
	budget := 0
	switch level {
	case contract.ThinkLow:
		budget = 2048
	case contract.ThinkMedium:
		budget = 4096
	case contract.ThinkHigh:
		budget = 16384
	case contract.ThinkXHigh:
		budget = 32768
	default:
		return 0
	}
	if outputTokens > 0 {
		maxBudget := outputTokens / 2
		if outputTokens > 16384 {
			maxBudget = outputTokens - 8192
		}
		if budget > maxBudget {
			budget = max(maxBudget, 1)
		}
	}
	return budget
}

// openAIMessages puts the joined system prompt at the top and then walks the
// conversation, because this API takes the system prompt as the first message
// rather than as a field of its own.
func openAIMessages(request contract.Request, includeReasoning bool) []openAIMessage {
	messages := []openAIMessage{}
	if joined := joinSystemBlocks(request.SystemBlocks); joined != "" {
		messages = append(messages, openAIMessage{Role: "system", Content: joined})
	}
	for _, message := range request.Messages {
		messages = append(messages, openAIMessagesForMessage(message, includeReasoning)...)
	}
	return messages
}

// joinSystemBlocks runs the system blocks together with a blank line between
// them, which is the whole system prompt for a provider with no block shape.
func joinSystemBlocks(blocks []contract.SystemBlock) string {
	pieces := []string{}
	for _, block := range blocks {
		if block.Text != "" {
			pieces = append(pieces, block.Text)
		}
	}
	return strings.Join(pieces, "\n\n")
}

// openAIMessagesFor turns one harness message into the one or more messages this
// API needs, because a result goes back as a message of its own rather than as a
// block inside the user's turn.
func openAIMessagesFor(message contract.Message) []openAIMessage {
	return openAIMessagesForMessage(message, false)
}

func openAIMessagesForMessage(message contract.Message, includeReasoning bool) []openAIMessage {
	written := []openAIMessage{}
	for _, result := range message.ToolResults {
		text := result.Text
		if result.Failed {
			text = failedToolResultPrefix + text
		}
		// A result with no call id is a picture on its own, riding at the end
		// of the prompt in the working context's pictures message; it answers
		// no call, so it goes only as the image part below.
		if result.CallID != "" {
			written = append(written, openAIMessage{Role: "tool", Content: text, ToolCallID: result.CallID})
		}
		// A tool message's content is text, so a picture follows as a user
		// message with an image part, named for the result it belongs to.
		if result.Picture != "" {
			written = append(written, openAIMessage{Role: "user", Content: []openAIPart{
				{Type: "text", Text: "the picture that came with " + result.Label + ":"},
				{Type: "image_url", ImageURL: &openAIImageURL{URL: "data:" + pictureMediaType(result.Picture) + ";base64," + result.Picture}},
			}})
		}
	}
	if message.Text == "" && len(message.ToolCalls) == 0 {
		return written
	}
	turn := openAIMessage{Role: string(message.Role), Content: message.Text}
	if includeReasoning && message.Role == contract.RoleAssistant && message.Reasoning != "" {
		turn.ReasoningContent = message.Reasoning
	}
	for _, call := range message.ToolCalls {
		arguments := string(call.Input)
		if strings.TrimSpace(arguments) == "" {
			arguments = "{}"
		}
		turn.ToolCalls = append(turn.ToolCalls, openAIToolCall{
			ID: call.ID, Type: "function",
			Function: openAICallFunction{Name: call.Name, Arguments: arguments},
		})
	}
	return append(written, turn)
}

// openAITools turns the tool specifications into the shape the API reads. They
// are sent even when the harness has switched the tools off, because the
// server renders them into the prompt and a prompt without them is different
// bytes from the working calls', which cost the local daemon its whole cache
// on every done check; the body's tool choice says none instead.
func openAITools(request contract.Request) []openAITool {
	tools := []openAITool{}
	for _, spec := range request.Tools {
		tools = append(tools, openAITool{Type: "function", Function: openAIFunction{
			Name:        spec.Name,
			Description: spec.Description,
			Parameters:  schemaForFields(spec.Fields),
		}})
	}
	return tools
}
