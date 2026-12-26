// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"slices"
	"strings"
)

// An agent's own program reaching an AI service directly.
//
// An agent's models are meant to be called through the gateway, where what
// is sent is masked, counted against a budget and written down. Its program
// runs in a box whose outbound connections are on the record
// (agent.egress), so one that went to a model provider by itself is in the
// log, and is worth a person's look: not forbidden here, but unseen by the
// gateway, the budget and the log of what the model was told.

// The AI services a program reaches directly: model APIs and the
// assistants' own sites. A host is matched exactly or as a subdomain of one
// of these, so lookalikes (openai.com.example.net) are not.
var aiHosts = map[string]string{
	"openai.com": "OpenAI", "chatgpt.com": "OpenAI",
	"anthropic.com": "Anthropic", "claude.ai": "Anthropic",
	"generativelanguage.googleapis.com": "Google Gemini", "gemini.google.com": "Google Gemini",
	"aiplatform.googleapis.com": "Google Vertex AI",
	"openai.azure.com":          "Azure OpenAI", "cognitiveservices.azure.com": "Azure AI",
	"copilot.microsoft.com": "Microsoft Copilot",
	"mistral.ai":            "Mistral",
	"api.cohere.com":        "Cohere", "api.cohere.ai": "Cohere",
	"api.groq.com": "Groq", "api.together.xyz": "Together AI", "api.fireworks.ai": "Fireworks AI",
	"deepseek.com":  "DeepSeek",
	"openrouter.ai": "OpenRouter",
	"perplexity.ai": "Perplexity",
	"x.ai":          "xAI", "grok.com": "xAI",
	"api-inference.huggingface.co": "Hugging Face", "router.huggingface.co": "Hugging Face",
	"integrate.api.nvidia.com": "NVIDIA NIM",
	"api.replicate.com":        "Replicate",
	"poe.com":                  "Poe",
}

// bedrock is AWS's, by region: bedrock-runtime.REGION.amazonaws.com.
const bedrock = "Amazon Bedrock"

// AIService names the AI service a host belongs to.
func AIService(host string) (string, bool) {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if i := strings.LastIndexByte(h, ':'); i > 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	if h == "" {
		return "", false
	}
	if strings.HasPrefix(h, "bedrock-runtime.") && strings.HasSuffix(h, ".amazonaws.com") {
		return bedrock, true
	}
	for {
		if s, ok := aiHosts[h]; ok {
			return s, true
		}
		i := strings.IndexByte(h, '.')
		if i < 0 || strings.Count(h, ".") < 2 {
			return "", false
		}
		h = h[i+1:]
	}
}

// Reach is one outbound connection an agent's program made, as the log
// recorded it.
type Reach struct {
	Agent string
	Host  string
}

// Direct is, for each AI service reached, the agents whose programs reached
// it, by name.
func Direct(in []Reach) map[string][]string {
	out := map[string][]string{}
	for _, r := range in {
		service, ok := AIService(r.Host)
		if ok && !slices.Contains(out[service], r.Agent) {
			out[service] = append(out[service], r.Agent)
		}
	}
	for _, names := range out {
		slices.Sort(names)
	}
	return out
}
