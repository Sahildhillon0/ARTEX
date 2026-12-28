package server

import "testing"

func TestOpencodeSiblingModelsURL(t *testing.T) {
	cases := []struct {
		in, other, here, there string
		ok                     bool
	}{
		{"https://opencode.ai/inference/go/openai/v1/models", "https://opencode.ai/inference/openai/v1/models", "Go", "Zen", true},
		{"https://opencode.ai/inference/openai/v1/models", "https://opencode.ai/inference/go/openai/v1/models", "Zen", "Go", true},
		{"https://OpenCode.ai/inference/go/anthropic/v1/models", "https://OpenCode.ai/inference/anthropic/v1/models", "Go", "Zen", true},
		{"https://opencode.ai/zen/v1/models", "", "", "", false},
		{"http://opencode.ai/inference/go/openai/v1/models", "", "", "", false},
		{"https://opencode.ai.evil.example/inference/go/openai/v1/models", "", "", "", false},
		{"https://api.openai.com/v1/models", "", "", "", false},
	}
	for _, c := range cases {
		other, here, there, ok := opencodeSiblingModelsURL(c.in)
		if other != c.other || here != c.here || there != c.there || ok != c.ok {
			t.Errorf("opencodeSiblingModelsURL(%q) = %q, %q, %q, %v; want %q, %q, %q, %v",
				c.in, other, here, there, ok, c.other, c.here, c.there, c.ok)
		}
	}
}
