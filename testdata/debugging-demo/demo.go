// Package demo embeds only the two hand-authored sessions in the walkthrough.
package demo

import "embed"

//go:embed rollout-main.jsonl rollout-reviewer.jsonl
var Sessions embed.FS
