package app

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// The description grows with its text whatever block it ends with: a
// description ending in a list, a quote or a table used to stay at the
// minimum height, showing only its first lines.
func TestDescriptionEditorGrowsWithLongText(t *testing.T) {
	body := strings.Repeat("一段很长的说明文字，用来撑开编辑区。\n\n", 30)
	cases := map[string]string{
		"paragraph": body + "结尾段落",
		"list":      body + "- 第一项\n- 第二项\n- 最后一项",
		"tasks":     body + "- [ ] 待办一\n- [x] 待办二",
		"quote":     body + "> 引用结尾",
		"table":     body + "| 阶段 | 状态 |\n| --- | --- |\n| 重构 | 已完成 |",
		"code":      body + "```\ncode\n```",
		"rule":      body + "---",
	}
	for name, md := range cases {
		t.Run(name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return core.Scroll{Children: []core.Node{descriptionEditor(cx, descriptionEditorProps{Value: func() string { return md }})}}
			}, nsgotest.Size(390, 844))
			app.Advance(time.Second)
			app.Settle()
			if h := app.Find("id:detail-desc-editor").Bounds().Size.Height; h < 800 {
				t.Fatalf("editor stayed %v tall for a description of 30+ paragraphs", h)
			}
		})
	}
}
