package app

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uirich "github.com/nsgo-dev/nsgo/ui/richeditor"
)

// descriptionEditorExtensions are the Markdown features a task description
// edits in place: headings, marks, lists, task lists, quotes, code and tables.
func descriptionEditorExtensions() []richeditor.Extension {
	return append(richeditor.StarterKit(richeditor.StarterOptions{}), richeditor.TableKit(richeditor.TableOptions{}))
}

const (
	descEditorMinHeight = 120
	descEditorPadY      = 8
)

type descriptionEditorProps struct {
	// Value is the description's Markdown; the editor follows changes made
	// elsewhere (AI rewrite, switching occurrence, source mode).
	Value    func() string
	ReadOnly bool
	// SourceMode shows the raw Markdown in a plain text field instead.
	SourceMode func() bool
	// OnEdit receives the Markdown after each change the user makes.
	OnEdit func(markdown string)
	// OnBlur runs when the editor gives the keyboard back.
	OnBlur func()
}

// descriptionEditor edits a description as live rich text, as the macOS
// client does: Markdown renders while it is typed ("# " makes a heading,
// "- [ ] " a task), with a formatting bar while it has the keyboard and an
// optional Markdown source mode. The stored text stays Markdown.
func descriptionEditor(cx *core.Scope, p descriptionEditorProps) core.Node {
	colors := ui.ColorsOf(cx)
	initial := p.Value()
	session, err := richeditor.NewSession(richeditor.SessionConfig{
		Extensions: descriptionEditorExtensions(),
		Markdown:   markdownForEditor(initial),
		ReadOnly:   p.ReadOnly,
	})
	if err != nil {
		return ui.TextView{Markdown: initial, Selectable: true}
	}

	// baseline is the editor's Markdown for the text it last loaded or the
	// user last wrote, so loading alone never counts as an edit; lastValue is
	// the description it reflects.
	baseline := markdownFromEditor(session.Markdown())
	lastValue := initial
	loading := false
	rev := core.NewSignal(cx, 0)
	stop := session.Subscribe(func(*richeditor.State, []*richeditor.Transaction) {
		rev.Update(func(n int) int { return n + 1 })
		if loading {
			return
		}
		out := markdownFromEditor(session.Markdown())
		if out == baseline {
			return
		}
		baseline, lastValue = out, out
		if p.OnEdit != nil {
			p.OnEdit(out)
		}
	})
	cx.Cleanup(stop)

	load := func(value string) {
		doc, err := richeditor.ParseMarkdown(session.State().Schema, markdownForEditor(value))
		if err != nil {
			return
		}
		loading = true
		session.SetContent(doc)
		loading = false
		baseline = markdownFromEditor(session.Markdown())
	}
	cx.Effect(func() {
		v := p.Value()
		if p.SourceMode != nil && p.SourceMode() {
			return
		}
		if v == lastValue {
			return
		}
		lastValue = v
		load(v)
	})

	focused := core.NewSignal(cx, false)
	ref := &richeditor.Ref{}

	active := func(name string, attrs richeditor.Attrs) func() bool {
		return func() bool {
			rev.Get()
			return session.IsActive(name, attrs)
		}
	}
	tool := func(icon func() *core.SVG, label, command string, args richeditor.Attrs, on func() bool) core.Node {
		return ui.IconButton{
			Icon: icon, Label: label, Selected: on, Size: 34, IconSize: 17,
			TestID: "desc-tool-" + command,
			OnPress: func() {
				session.RunNamed(command, args)
				session.Focus()
				cx.PlayHaptic(core.HapticSelection)
			},
		}
	}
	toolbar := core.Show{
		When: func() bool { return focused.Get() && !p.ReadOnly },
		Then: func(*core.Scope) core.Node {
			return core.Scroll{
				Horizontal: true,
				TestID:     "desc-toolbar",
				Style:      core.Style{FlexShrink: 0},
				Children: []core.Node{core.View{
					Style: core.Style{Direction: core.Row, Gap: 2, Padding: core.Symmetric(2, 0)},
					Children: []core.Node{
						tool(lucide.Heading2, "标题", "toggleHeading", richeditor.Attrs{"level": 2}, active("heading", richeditor.Attrs{"level": 2})),
						tool(lucide.Bold, "加粗", "toggleBold", nil, active("bold", nil)),
						tool(lucide.Italic, "斜体", "toggleItalic", nil, active("italic", nil)),
						tool(lucide.Strikethrough, "删除线", "toggleStrike", nil, active("strike", nil)),
						tool(lucide.ListChecks, "待办清单", "toggleTaskList", nil, active("taskList", nil)),
						tool(lucide.List, "无序列表", "toggleBulletList", nil, active("bulletList", nil)),
						tool(lucide.ListOrdered, "有序列表", "toggleOrderedList", nil, active("orderedList", nil)),
						tool(lucide.TextQuote, "引用", "toggleBlockquote", nil, active("blockquote", nil)),
						tool(lucide.Code, "代码块", "toggleCodeBlock", nil, active("codeBlock", nil)),
					},
				}},
			}
		},
	}

	// The editor scrolls inside a box of a set height; grow that box with the
	// text so the page scrolls as one, as a multiline field does.
	height := func() core.Points {
		rev.Get()
		doc := session.State().Doc
		if doc.Content.Size <= 2 {
			return descEditorMinHeight
		}
		top := ref.PageBounds(1)
		bottom, ok := descriptionBottom(doc, ref)
		if top.Size.Height <= 0 || !ok {
			return descEditorMinHeight
		}
		h := bottom - top.Origin.Y + 2*descEditorPadY + 28
		return max(descEditorMinHeight, h)
	}

	editor := uirich.View{
		Editor:      session,
		Ref:         ref,
		TestID:      "detail-desc-editor",
		Label:       "任务描述",
		Placeholder: "添加备注，# 标题、- [ ] 清单会即时排版…",
		OnFocus:     func() { focused.Set(true) },
		OnBlur: func() {
			focused.Set(false)
			if p.OnBlur != nil {
				p.OnBlur()
			}
		},
		StyleFunc: func() core.Style {
			return core.Style{Height: core.Pt(height()), MinHeight: core.Pt(descEditorMinHeight)}
		},
		StylesFunc: func() richeditor.Styles {
			return richeditor.Styles{
				Content: core.Style{Padding: core.Symmetric(descEditorPadY, 0), FontSize: 14.5, LineHeight: 22, Color: colors.Text()},
				Caret:   core.Style{Background: colors.Accent()},
			}
		},
	}

	source := base.Input{
		Value:       p.Value,
		OnChange:    func(v string) { p.OnEdit(v) },
		Placeholder: "Markdown 源码",
		Label:       "任务描述源码",
		Multiline:   true,
		Readonly:    p.ReadOnly,
		TestID:      "detail-desc-input",
		Style: core.Style{
			FontSize: 14, LineHeight: 21, MinHeight: core.Pt(140), Padding: core.All(10),
			CornerRadius: 8, BorderWidth: 1, TextAlignVertical: core.TextAlignVerticalTop,
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Color: colors.Text(), Background: colors.Inset(), BorderColor: colors.Border(),
				PlaceholderColor: colors.Faint(), CaretColor: colors.Accent(), SelectionColor: cx.Palette().Selection,
			}
		},
	}

	return core.View{
		Style: core.Style{Gap: 4},
		Children: []core.Node{
			core.Show{
				When: func() bool { return p.SourceMode != nil && p.SourceMode() },
				Then: func(*core.Scope) core.Node { return source },
				Else: func(*core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{toolbar, editor}}
				},
			},
		},
	}
}

// descriptionBottom is the lowest line of the document's last block in the
// surface. The end of the document is no caret place when it closes a list,
// a quote or a table, so the lines of every text block and leaf inside the
// last block are measured instead: the lowest of a table's last row may be
// in any of its cells.
func descriptionBottom(doc *richeditor.Node, ref *richeditor.Ref) (core.Points, bool) {
	last := doc.Content.LastChild()
	if last == nil {
		return 0, false
	}
	start := doc.Content.Size - last.NodeSize()
	var bottom core.Points
	found := false
	measure := func(pos int) {
		b := ref.PageBounds(pos)
		if b.Size.Height > 0 {
			bottom = max(bottom, b.Origin.Y+b.Size.Height)
			found = true
		}
	}
	if last.IsTextblock() || last.IsLeaf() {
		measure(doc.Content.Size - 1)
		if !found {
			measure(start)
		}
		return bottom, found
	}
	last.Descendants(func(node *richeditor.Node, pos int, _ *richeditor.Node, _ int) bool {
		at := start + 1 + pos
		switch {
		case node.IsTextblock():
			measure(at + node.NodeSize() - 1)
			return false
		case node.IsLeaf() && node.IsBlock():
			measure(at)
			return false
		}
		return true
	})
	return bottom, found
}
