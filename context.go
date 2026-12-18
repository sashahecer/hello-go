package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
)

/*
 * Context compression: the conversation grows with every message and tool
 * result, but the model only has a limited context window. Once the estimated
 * size crosses the limit, the oldest messages are dropped so the chat can
 * continue indefinitely.
 *
 * The Messages API has two invariants that must be preserved:
 *   1. the first message must be a user message;
 *   2. a tool_result message must directly follow the assistant message that
 *      holds the matching tool_use.
 * So we only ever cut at "safe" boundaries — real user text messages (not
 * tool results). The removed history is then handed to a compression
 * sub-agent — a separate model call — that summarizes it and drops
 * unimportant details; the summary replaces the removed messages. If the
 * sub-agent call fails, we fall back to a plain short notice pair.
 *
 * Message sizes are estimated from their JSON encoding, which keeps this file
 * independent of SDK struct internals.
 */

const (
	// Start dropping old messages once the estimate goes above this.
	defaultContextTokenLimit = 60000
	// Target size of the newest messages kept after compression.
	defaultContextKeepTokens = 30000
	// MaxTokens for the compression sub-agent's summary.
	defaultContextSummaryTokens = 2000
)

// compressContext drops the oldest messages once the estimated token count
// of the conversation exceeds the configured limit. It keeps the newest
// messages (up to contextKeepTokens). The dropped history is fed to a
// compression sub-agent (see summarizeMessages) whose summary replaces the
// removed messages, so important details survive while unimportant ones are
// omitted; if the sub-agent fails, a plain short notice is used instead.
// If no safe cut point fits the budget, the conversation is returned
// unchanged rather than risk a broken request.
func (a *Agent) compressContext(ctx context.Context, conversation []anthropic.MessageParam) []anthropic.MessageParam {
	if len(conversation) < 2 {
		return conversation
	}

	// tokensAfter[i] is the estimated token count of conversation[i:].
	tokensAfter := make([]int, len(conversation)+1)
	for i := len(conversation) - 1; i >= 0; i-- {
		tokensAfter[i] = tokensAfter[i+1] + messageTokens(conversation[i])
	}
	if tokensAfter[0] <= a.contextTokenLimit {
		return conversation
	}

	// Scan cut points from the front and keep the largest tail that fits:
	// tails only shrink as the cut moves forward, so the first safe
	// boundary whose tail fits the budget is the best cut.
	for cut := 1; cut < len(conversation); cut++ {
		if !isSafeCutPoint(conversation[cut]) {
			continue
		}
		if tokensAfter[cut] > a.contextKeepTokens {
			continue
		}

		removedTokens := tokensAfter[0] - tokensAfter[cut]
		fmt.Printf("context: compressing — summarizing %d oldest messages (~%d tokens) via sub-agent, keeping %d (~%d tokens)\n",
			cut, removedTokens, len(conversation)-cut, tokensAfter[cut])

		// Feed the dropped history to the compression sub-agent and put its
		// summary in place of the removed messages. If the call fails (or
		// summaries are disabled), fall back to a plain drop notice.
		summary := ""
		if a.contextSummary {
			var err error
			summary, err = a.summarizeMessages(ctx, conversation[:cut])
			if err != nil {
				fmt.Printf("context: summary sub-agent failed (%v); dropping without summary\n", err)
			}
		}
		replacement := compressionNotice(cut, removedTokens)
		if summary != "" {
			replacement = summaryNotice(summary, cut, removedTokens)
		}
		return append(replacement, conversation[cut:]...)
	}

	// No safe cut point fits the budget; leave the conversation as is.
	return conversation
}

// compressionNotice builds the user/assistant message pair that replaces the
// dropped history. The pair keeps strict role alternation so the request
// stays valid for any Messages API implementation.
func compressionNotice(dropped, removedTokens int) []anthropic.MessageParam {
	note := fmt.Sprintf(
		"[system notice: the conversation history was compacted to fit the context window — %d oldest messages (~%d tokens) were removed. Continue with the messages that follow.]",
		dropped, removedTokens)
	return []anthropic.MessageParam{
		{
			Role:    anthropic.MessageParamRole("user"),
			Content: []anthropic.ContentBlockParamUnion{{OfText: &anthropic.TextBlockParam{Text: note}}},
		},
		{
			Role:    anthropic.MessageParamRole("assistant"),
			Content: []anthropic.ContentBlockParamUnion{{OfText: &anthropic.TextBlockParam{Text: "Understood — continuing with the remaining context."}}},
		},
	}
}

// summarySystemPrompt instructs the compression sub-agent: keep what matters
// in condensed form, drop the rest.
const summarySystemPrompt = `You are a context-compression sub-agent. You will receive a fragment of an older conversation between a user and a coding agent. Your summary will replace that fragment, so it must carry everything still needed to continue the work.

Keep, in condensed form:
- the user's goals, requirements and constraints, with exact names, paths, numbers and settings;
- key decisions and the reasons behind them;
- important facts about the codebase: file layout, functions, types, libraries, versions;
- unresolved problems, open questions and agreed next steps;
- exact error messages or short code snippets that are still relevant.

Drop unimportant details: greetings and small talk, dead-end attempts, verbose tool outputs, raw dumps and repeated information. Never invent facts that are not in the fragment. Answer with the summary only — no preamble, no questions, no comments about the summarization itself — in the language the conversation used, as plain text.`

// summaryInstruction is the final user message appended to the dropped
// history fragment before it is sent to the sub-agent.
const summaryInstruction = "Summarize the conversation fragment above according to your instructions, as compactly as possible without losing anything important."

// summarizeMessages runs the compression sub-agent: it sends the dropped
// conversation fragment to the model with the summary system prompt and
// returns the summary text. The fragment already forms a valid request (it
// starts with a user message and ends on a safe boundary), so it is sent
// as is, with the instruction appended.
func (a *Agent) summarizeMessages(ctx context.Context, dropped []anthropic.MessageParam) (string, error) {
	messages := make([]anthropic.MessageParam, 0, len(dropped)+1)
	messages = append(messages, dropped...)
	messages = append(messages, anthropic.MessageParam{
		Role: anthropic.MessageParamRole("user"),
		Content: []anthropic.ContentBlockParamUnion{
			{OfText: &anthropic.TextBlockParam{Text: summaryInstruction}},
		},
	})

	message, err := a.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     agentModel,
		MaxTokens: int64(a.contextSummaryTokens),
		Messages:  messages,
		System:    []anthropic.TextBlockParam{{Text: summarySystemPrompt}},
	})
	if err != nil {
		return "", err
	}

	var summary strings.Builder
	for _, content := range message.Content {
		if content.Type == "text" {
			if summary.Len() > 0 {
				summary.WriteString("\n")
			}
			summary.WriteString(content.Text)
		}
	}
	return strings.TrimSpace(summary.String()), nil
}

// summaryNotice builds the user/assistant message pair that replaces the
// dropped history when the sub-agent produced a summary. The pair keeps
// strict role alternation so the request stays valid.
func summaryNotice(summary string, dropped, removedTokens int) []anthropic.MessageParam {
	note := fmt.Sprintf(
		"[system notice: the conversation history was compacted to fit the context window. A compression sub-agent summarized %d oldest messages (~%d tokens) and dropped unimportant details. Summary of the removed part:\n\n%s\n\nContinue with the messages that follow.]",
		dropped, removedTokens, summary)
	return []anthropic.MessageParam{
		{
			Role: anthropic.MessageParamRole("user"),
			Content: []anthropic.ContentBlockParamUnion{
				{OfText: &anthropic.TextBlockParam{Text: note}},
			},
		},
		{
			Role: anthropic.MessageParamRole("assistant"),
			Content: []anthropic.ContentBlockParamUnion{
				{OfText: &anthropic.TextBlockParam{Text: "Understood — continuing with the summarized context."}},
			},
		},
	}
}

// messageTokens returns a rough token estimate for a single message: the
// length of its JSON encoding divided by 4 (roughly four characters per
// token) plus a little framing overhead. The estimate only decides when to
// compress, so being off by 10-20% is fine.
func messageTokens(message anthropic.MessageParam) int {
	data, err := json.Marshal(message)
	if err != nil {
		// Marshaling never fails in practice; count a broken message as
		// huge so it gets dropped first.
		return 1 << 30
	}
	return len(data)/4 + 8
}

// messagePeek mirrors the small part of the wire format needed to classify a
// message: its role and the type of each content block.
type messagePeek struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// isSafeCutPoint reports whether the conversation may be truncated right
// before this message. The API requires the first message to be a user
// message and forbids orphaned tool_result blocks, so a safe cut point is a
// user message that carries real text, not tool results.
func isSafeCutPoint(message anthropic.MessageParam) bool {
	data, err := json.Marshal(message)
	if err != nil {
		return false
	}
	var peek messagePeek
	if err := json.Unmarshal(data, &peek); err != nil {
		return false
	}
	if peek.Role != "user" {
		return false
	}
	// Content may be a plain string or an array of blocks; only the array
	// form can carry tool_result blocks.
	var blocks []struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(peek.Content, &blocks); err != nil {
		return true // plain string content: a real user message
	}
	for _, block := range blocks {
		if block.Type == "tool_result" {
			return false
		}
	}
	return true
}

// envInt reads an integer setting from the environment, falling back to
// fallback when it is unset or not a number.
func envInt(name string, fallback int) int {
	if value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil {
		return value
	}
	return fallback
}

// envBool reads a boolean setting from the environment, falling back to
// fallback when it is unset or not a recognized boolean word.
func envBool(name string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return fallback
}