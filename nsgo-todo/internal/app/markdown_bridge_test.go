package app

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base/richeditor"
)

func editorRoundTrip(t *testing.T, src string) string {
	t.Helper()
	s, err := richeditor.NewSession(richeditor.SessionConfig{Extensions: descriptionEditorExtensions(), Markdown: markdownForEditor(src)})
	if err != nil {
		t.Fatal(err)
	}
	return markdownFromEditor(s.Markdown())
}

// Opening a description in the rich editor must not rewrite it: line
// breaks, task lists, code and tables survive a load and save unchanged.
func TestDescriptionEditorKeepsMarkdownAndLineBreaks(t *testing.T) {
	for _, src := range []string{
		"第一行\n第二行（软换行）\n第三行",
		"## 本周进展\n\n- [x] 完成架构设计\n- [ ] 编写测试\n\n**重点**：同步给 *团队*。",
		"1. 第一步\n2. 第二步\n\n> 引用一段\n\n```go\nfmt.Println(1)  \nfmt.Println(2)\n```",
		"链接 [文档](https://example.com) 和 `code`，~~删除~~",
		"| a | b |\n| --- | --- |\n| 1 | 2 |",
		"",
	} {
		if got := editorRoundTrip(t, src); got != src {
			t.Errorf("round trip changed the description:\n in: %q\nout: %q", src, got)
		}
	}
}
