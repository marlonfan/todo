package app

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"nsgo-todo/internal/domain"
)

// ThemeMode selects light, dark or system appearance.
type ThemeMode string

const (
	ThemeSystem ThemeMode = "system"
	ThemeLight  ThemeMode = "light"
	ThemeDark   ThemeMode = "dark"
)

// TodoTheme builds NSGo's theme on the same warm editorial palette as the
// macOS client (mygo-todo design_tokens.go), so every client reads as one app:
//   - Light: #FAF9F6 (canvas) / #FFFFFF (cards) / #F5F3EE (inset) / #C46849 (terracotta accent)
//   - Dark:  #181715 (canvas) / #232220 (cards) / #1E1D1B (inset) / #D67E60 (warm terracotta accent)
func TodoTheme() *core.Theme {
	t := core.DefaultTheme()

	lightText := core.RGB(0x2C2A29)
	darkText := core.RGB(0xECEAE4)

	t.Light = core.Palette{
		Background:     core.RGB(0xFAF9F6),
		Surface:        core.RGB(0xFFFFFF),
		SurfaceHover:   core.RGBA(0x1C1917, 0.04),
		SurfacePressed: core.RGBA(0x1C1917, 0.08),
		Border:         core.RGB(0xE3DFD6),
		Text:           lightText,
		TextMuted:      core.RGB(0x646058),
		Accent:         core.RGB(0xC46849),
		AccentHover:    core.RGB(0xB0573A),
		AccentPressed:  core.RGB(0x9A4B31),
		AccentText:     core.RGB(0xFFFFFF),
		Danger:         core.RGB(0xBE524B),
		Warning:        core.RGB(0xA46B2F),
		Success:        core.RGB(0x4A7D62),
		Selection:      core.RGBA(0xC46849, 0.16),
		Focus:          core.RGBA(0xC46849, 0.60),
		Scrollbar:      lightText.Faded(0.28),
		Colors: map[string]core.Color{
			"inset":       core.RGB(0xF5F3EE),
			"raised":      core.RGB(0xFFFFFF),
			"field":       core.RGB(0xF2F0EA),
			"fieldBorder": core.RGB(0xE3DFD6),
			"line":        core.RGB(0xEEECE6),
			"faint":       core.RGB(0x8B867D),
			"accentFill":  core.RGB(0xC46849),
			"accentSoft":  core.RGB(0xF6E8E2),
			"aiAccent":    core.RGB(0x3E8A83),
			"aiSoft":      core.RGB(0xE6F1EF),
			"scrim":       core.RGBA(0x1C1917, 0.36),
			"light":       lightText,
			"onLight":     core.RGB(0xFAF9F6),
			"track":       lightText.Faded(0.24),
			"knob":        core.RGB(0xFFFFFF),
			"code":        core.RGB(0x3A3631),
			"info":        core.RGB(0x3E8A83),
			"down":        core.RGB(0xBE524B),
			"cardBorder":  core.RGBA(0x1C1917, 0.08),
		},
	}

	t.Dark = core.Palette{
		Background:     core.RGB(0x181715),
		Surface:        core.RGB(0x232220),
		SurfaceHover:   core.RGBA(0xFFFCF5, 0.06),
		SurfacePressed: core.RGBA(0xFFFCF5, 0.11),
		Border:         core.RGB(0x3C3A35),
		Text:           darkText,
		TextMuted:      core.RGB(0xA8A39A),
		Accent:         core.RGB(0xD67E60),
		AccentHover:    core.RGB(0xE08E72),
		AccentPressed:  core.RGB(0xC46C4F),
		AccentText:     core.RGB(0x191816),
		Danger:         core.RGB(0xDC7C73),
		Warning:        core.RGB(0xD6A061),
		Success:        core.RGB(0x72B58D),
		Selection:      core.RGBA(0xD67E60, 0.22),
		Focus:          core.RGBA(0xD67E60, 0.75),
		Scrollbar:      darkText.Faded(0.32),
		Colors: map[string]core.Color{
			"inset":       core.RGB(0x1E1D1B),
			"raised":      core.RGB(0x33312E),
			"field":       core.RGB(0x2A2926),
			"fieldBorder": core.RGB(0x3C3A35),
			"line":        core.RGB(0x2F2D29),
			"faint":       core.RGB(0x7D7870),
			"accentFill":  core.RGB(0xD67E60),
			"accentSoft":  core.RGBA(0xD67E60, 0.16),
			"aiAccent":    core.RGB(0x6FB8AE),
			"aiSoft":      core.RGBA(0x6FB8AE, 0.14),
			"scrim":       core.RGBA(0x0C0B0A, 0.62),
			"light":       darkText,
			"onLight":     core.RGB(0x181715),
			"track":       darkText.Faded(0.28),
			"knob":        core.RGB(0xF5F3EE),
			"code":        core.RGB(0xE2DCD2),
			"info":        core.RGB(0x6FB8AE),
			"down":        core.RGB(0xDC7C73),
			"cardBorder":  core.RGBA(0xFFFCF5, 0.08),
		},
	}

	return t
}

func applyThemeMode(cx *core.Scope, mode ThemeMode) {
	switch mode {
	case ThemeLight:
		cx.SetAppearance(core.AppearanceLight)
	case ThemeDark:
		cx.SetAppearance(core.AppearanceDark)
	default:
		cx.SetAppearance(core.AppearanceSystem)
	}
}

func cardBorderColor(cx *core.Scope) core.Color {
	if c, ok := cx.Palette().Colors["cardBorder"]; ok && c != 0 {
		return c
	}
	return ui.ColorsOf(cx).Border()
}

func paletteColorOr(cx *core.Scope, key string, fallback func() core.Color) core.Color {
	if c, ok := cx.Palette().Colors[key]; ok && c != 0 {
		return c
	}
	return fallback()
}

func accentSoftColor(cx *core.Scope) core.Color {
	return paletteColorOr(cx, "accentSoft", func() core.Color { return ui.TintsOf(cx).Accent() })
}

func aiAccentColor(cx *core.Scope) core.Color {
	return paletteColorOr(cx, "aiAccent", func() core.Color { return ui.ColorsOf(cx).Info() })
}

func aiSoftColor(cx *core.Scope) core.Color {
	return paletteColorOr(cx, "aiSoft", func() core.Color { return ui.TintsOf(cx).Info() })
}

func scrimColor(cx *core.Scope) core.Color {
	return paletteColorOr(cx, "scrim", func() core.Color { return core.RGBA(0x0F172A, 0.36) })
}

// sectionStrip renders a full-bleed slim #F8FAFC section divider band with top/bottom hairlines.
func sectionStrip(cx *core.Scope, title string, titleColor func() core.Color, right core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	if titleColor == nil {
		titleColor = colors.Muted
	}
	children := []core.Node{
		core.Text{
			Content:   title,
			Style:     core.Style{FontSize: 11.5, FontWeight: ui.Semibold, FlexGrow: 1},
			StyleFunc: ui.Colored(titleColor),
		},
	}
	if right != nil {
		children = append(children, right)
	}
	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			MinHeight:      core.Pt(28),
			Padding:        core.Symmetric(5, 16),
			Borders:        core.Edges{Top: 1, Bottom: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   colors.Inset(),
				BorderColors: core.EdgeColors{Top: colors.Line(), Bottom: colors.Line()},
			}
		},
		Children: children,
	}
}

// insetHairline renders a 1pt horizontal hairline inset from the left edge.
func insetHairline(cx *core.Scope, left core.Points) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Height: core.Pt(1), Margin: core.Edges{Left: left}},
		StyleFunc: ui.Filled(colors.Line),
	}
}

// v5SheetPopupStyle computes keyboard-safe bottom sheet styling so Android's
// soft keyboard never buries input fields or submit buttons.
func v5SheetPopupStyle(cx *core.Scope) core.Style {
	colors := ui.ColorsOf(cx)
	env := cx.Env()
	kb := env.KeyboardHeight()
	bottom := env.SafeArea().Bottom + 14
	if kb > 0 {
		bottom = kb + 12
	}
	return core.Style{
		Gap:         10,
		Padding:     core.Edges{Top: 8, Right: 16, Bottom: bottom, Left: 16},
		CornerRadii: core.Corners{TopLeft: 16, TopRight: 16},
		Background:  colors.Surface(),
		MaxHeight:   core.Pct(92),
		Overflow:    core.Hidden,
	}
}

// v5Sheet is a keyboard-aware, swipeable bottom sheet matching V5 styling.
func v5Sheet(cx *core.Scope, open func() bool, onClose func(), children ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	handle := core.View{
		Style: core.Style{
			Width:        core.Pt(36),
			Height:       core.Pt(4),
			CornerRadius: 2,
			AlignSelf:    core.AlignCenter,
			Margin:       core.Edges{Bottom: 2},
		},
		StyleFunc: ui.Filled(colors.Track),
	}
	return base.Sheet{
		Open: open,
		OnOpenChange: func(next bool, _ base.Reason) {
			if !next && onClose != nil {
				onClose()
			}
		},
		CloseOnSwipe:  true,
		BackdropStyle: core.Style{Background: core.RGBA(0x0F172A, 0.42)},
		PopupStyleFunc: func() core.Style {
			return v5SheetPopupStyle(cx)
		},
		Children: append([]core.Node{handle}, children...),
	}
}

// v5Page renders a full-bleed NavPage with a frameless custom V5 header
// (bypassing Android's native Material Toolbar so custom header controls render 1:1).
func v5Page(cx *core.Scope, testID string, onBack func(), header core.Node, body ...core.Node) base.NavPage {
	colors := ui.ColorsOf(cx)
	var pageChildren []core.Node
	if header != nil {
		pageChildren = append(pageChildren, core.View{
			Style: core.Style{
				PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea},
			},
			StyleFunc: ui.Filled(colors.Background),
			Children:  []core.Node{header},
		})
	}
	pageChildren = append(pageChildren, body...)

	return base.NavPage{
		TestID:       testID,
		HeaderHidden: true,
		OnBackPress:  onBack,
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Background()}
		},
		Children: []core.Node{
			core.View{
				Style:    ui.FillRest,
				Children: pageChildren,
			},
		},
	}
}

// v5SimpleHeader renders a compact 46pt V5 frameless page header with optional back button, title, leading, and trailing controls.
func v5SimpleHeader(cx *core.Scope, title string, titleFn func() string, onBack func(), leading []core.Node, trailing []core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	var leftNodes []core.Node
	if onBack != nil {
		leftNodes = append(leftNodes, ui.IconButton{
			Icon:    lucide.ChevronLeft,
			Label:   "返回",
			Size:    34,
			Tint:    colors.Text,
			OnPress: onBack,
		})
	}
	leftNodes = append(leftNodes, leading...)

	titleNode := core.Text{
		Content:     title,
		ContentFunc: titleFn,
		MaxLines:    1,
		Role:        core.RoleHeader,
		Style: core.Style{
			FontSize:   17.5,
			FontWeight: ui.Semibold,
			FlexGrow:   1,
			FlexShrink: 1,
		},
		StyleFunc: ui.Colored(colors.Text),
	}

	children := make([]core.Node, 0, len(leftNodes)+1+len(trailing))
	children = append(children, leftNodes...)
	children = append(children, titleNode)
	children = append(children, trailing...)

	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        6,
			MinHeight:  core.Pt(46),
			Padding:    core.Edges{Top: 4, Right: 12, Bottom: 4, Left: 12},
			Borders:    core.Edges{Bottom: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   colors.Background(),
				BorderColors: core.EdgeColors{Bottom: colors.Line()},
			}
		},
		Children: children,
	}
}

// cardStyle creates a crisp flat hairline surface without blurred shadow overdraw.
func cardStyle(cx *core.Scope) core.Style {
	colors := ui.ColorsOf(cx)
	return core.Style{
		Background:  colors.Surface(),
		BorderWidth: 1,
		BorderColor: cardBorderColor(cx),
	}
}

// floatingCardStyle adds subtle cool slate elevation for non-scrolling modals/auth cards.
func floatingCardStyle(cx *core.Scope) core.Style {
	s := cardStyle(cx)
	if cx.Dark() {
		s.Shadows = []core.BoxShadow{
			ui.Shadow(0, 4, 14, 0, core.RGBA(0x020617, 0.45)),
		}
	} else {
		s.Shadows = []core.BoxShadow{
			ui.Shadow(0, 2, 10, -2, core.RGBA(0x0F172A, 0.08)),
		}
	}
	return s
}

// priorityColor maps task priority (0-3) to semantic tones.
func priorityColor(cx *core.Scope, priority int) core.Color {
	colors := ui.ColorsOf(cx)
	switch {
	case priority > 0:
		return colors.Danger()
	case priority < 0:
		return colors.Info()
	default:
		return colors.Faint()
	}
}

// softenCategoryColor blends category colors slightly for balanced contrast in light/dark themes.
func softenCategoryColor(cx *core.Scope, hex string) core.Color {
	colors := ui.ColorsOf(cx)
	rgb, ok := domain.ParseHexRGB(hex)
	if !ok {
		return colors.Accent()
	}
	raw := core.RGB(rgb)
	if cx.Dark() {
		return ui.Mix(raw, colors.Text(), 0.14)
	}
	return ui.Mix(raw, colors.Muted(), 0.12)
}

// Category colors tuned to the warm editorial palette shared with macOS.
var categoryColorPresets = []string{
	"#C46849",
	"#C9883A",
	"#4A7D62",
	"#3E8A83",
	"#5873B8",
	"#8E5B8A",
	"#B85C6E",
	"#7D7870",
}

var categoryEmojiPresets = []string{
	"📁", "💼", "🏠", "📚", "🎯", "💡", "🛒", "🏃", "🌿", "⭐",
}
