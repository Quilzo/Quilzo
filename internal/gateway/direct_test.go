// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"slices"
	"testing"
)

func TestAnAIServiceIsKnownByItsHostAndNotByALookalike(t *testing.T) {
	for host, want := range map[string]string{
		"api.openai.com": "OpenAI", "platform.openai.com": "OpenAI", "chatgpt.com": "OpenAI",
		"API.Anthropic.com.": "Anthropic", "claude.ai:443": "Anthropic",
		"myco.openai.azure.com": "Azure OpenAI", "bedrock-runtime.eu-west-1.amazonaws.com": "Amazon Bedrock",
		"generativelanguage.googleapis.com": "Google Gemini",
	} {
		if got, ok := AIService(host); !ok || got != want {
			t.Errorf("%s: %q %v", host, got, ok)
		}
	}
	for _, host := range []string{"openai.com.evil.example", "notopenai.com", "example.com", "", "azure.com", "amazonaws.com", "s3.amazonaws.com"} {
		if s, ok := AIService(host); ok {
			t.Errorf("%s was taken for %s", host, s)
		}
	}
}

// Each service lists an agent once, however often its program went there;
// anything else a program reached is not listed.
func TestAnAgentReachingAModelDirectlyIsNamedOnce(t *testing.T) {
	got := Direct([]Reach{
		{Agent: "tidy", Host: "api.openai.com"},
		{Agent: "tidy", Host: "API.OpenAI.com"},
		{Agent: "helper", Host: "platform.openai.com"},
		{Agent: "helper", Host: "api.anthropic.com"},
		{Agent: "tidy", Host: "pypi.org"},
	})
	if len(got) != 2 || !slices.Equal(got["OpenAI"], []string{"helper", "tidy"}) || !slices.Equal(got["Anthropic"], []string{"helper"}) {
		t.Fatalf("%v", got)
	}
	if got := Direct(nil); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}
