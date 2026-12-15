package app

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func settingsTab(cx *core.Scope, state *AppState) core.Node {
	nav := base.NewNav(cx, "settings")

	cx.Effect(func() {
		if state.activeTab.Get() == 3 {
			state.hideTabBar.Set(nav.Depth() > 0)
		}
	})

	cx.Effect(func() {
		sub := state.settingsSubRoute.Get()
		if sub == "" {
			return
		}
		state.settingsSubRoute.Set("")
		if d := nav.Depth(); d > 0 {
			nav.Pop(d)
		}
		nav.Push(sub)
	})

	return nav.Stack(ui.FillRest, func(cx *core.Scope, route string, _ func() int) base.NavPage {
		switch route {
		case "categories":
			return categoriesPage(cx, state, func() { nav.Pop(1) })
		case "sync":
			return syncPage(cx, state, func() { nav.Pop(1) })
		default:
			return settingsPage(cx, state, nav)
		}
	})
}

func settingsPage(cx *core.Scope, state *AppState, nav *base.Nav[string]) base.NavPage {
	colors := ui.ColorsOf(cx)
	logoutConfirm := core.NewSignal(cx, false)

	header := core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			MinHeight:      core.Pt(46),
			Padding:        core.Edges{Top: 4, Right: 14, Bottom: 4, Left: 16},
			Borders:        core.Edges{Bottom: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   colors.Background(),
				BorderColors: core.EdgeColors{Bottom: colors.Line()},
			}
		},
		Children: []core.Node{
			core.Text{
				Content:   "我的",
				Role:      core.RoleHeader,
				Style:     core.Style{FontSize: 18, FontWeight: ui.Semibold},
				StyleFunc: ui.Colored(colors.Text),
			},
			ui.IconButton{
				Icon: func() *core.SVG {
					if cx.Dark() {
						return lucide.Sun()
					}
					return lucide.Moon()
				},
				Label:  "切换深浅主题",
				TestID: "settings-theme-toggle",
				Size:   34,
				Tint:   colors.Muted,
				OnPress: func() {
					if cx.Dark() {
						state.SetThemeMode(ThemeLight)
					} else {
						state.SetThemeMode(ThemeDark)
					}
				},
			},
		},
	}

	themeSegBtn := func(mode ThemeMode, label, testID string) core.Node {
		active := func() bool { return state.themeMode.Get() == mode }
		return base.Button{
			Label:  label,
			TestID: testID,
			OnPress: func(core.PressEvent) {
				state.SetThemeMode(mode)
			},
			Style: core.Style{
				Height:         core.Pt(26),
				Padding:        core.Symmetric(0, 10),
				CornerRadius:   6,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.AccentFill()}
				}
				return core.Style{Background: core.Transparent}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 12, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{Color: colors.OnAccent(), FontWeight: ui.Semibold}
						}
						return core.Style{Color: colors.Muted()}
					},
				},
			},
		}
	}

	kpiCell := func(label string, valFn func() string, tintFn func() core.Color, withRightBorder bool) core.Node {
		borders := core.Edges{}
		if withRightBorder {
			borders.Right = 1
		}
		return core.View{
			Style: core.Style{
				FlexGrow:   1,
				FlexBasis:  core.Pt(0),
				Padding:    core.Symmetric(4, 6),
				AlignItems: core.AlignCenter,
				Gap:        2,
				Borders:    borders,
			},
			StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Right: colors.Line()}}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: valFn,
					Style:       core.Style{FontSize: 17, FontWeight: ui.Semibold},
					StyleFunc:   ui.Colored(tintFn),
				},
				core.Text{
					Content:   label,
					Style:     core.Style{FontSize: 11},
					StyleFunc: ui.Colored(colors.Muted),
				},
			},
		}
	}

	settingsRow := func(icon func() *core.SVG, title string, iconTint func() core.Color, valueFn func() string, badgeNode core.Node, danger bool, testID string, onPress func()) core.Node {
		if iconTint == nil {
			iconTint = colors.Muted
		}
		titleColor := colors.Text
		if danger {
			iconTint = colors.Danger
			titleColor = colors.Danger
		}
		children := []core.Node{
			ui.Icon(icon, 17, iconTint),
			core.Text{
				Content:   title,
				Style:     core.Style{FontSize: 14.5, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: 1},
				StyleFunc: ui.Colored(titleColor),
			},
		}
		if badgeNode != nil {
			children = append(children, badgeNode)
		} else if valueFn != nil {
			children = append(children, core.Text{
				ContentFunc: valueFn,
				MaxLines:    1,
				Style:       core.Style{FontSize: 12.5, FlexShrink: 1},
				StyleFunc:   ui.Colored(colors.Muted),
			})
		}
		if onPress != nil && !danger {
			children = append(children, ui.Icon(lucide.ChevronRight, 15, colors.Faint))
		}

		return base.Button{
			Label:  title,
			TestID: testID,
			OnPress: func(core.PressEvent) {
				if onPress != nil {
					cx.PlayHaptic(core.HapticSelection)
					onPress()
				}
			},
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        11,
				MinHeight:  core.Pt(46),
				Padding:    core.Symmetric(10, 16),
			},
			StyleFunc: func() core.Style {
				if onPress != nil {
					return core.Style{Background: colors.Background(), Active: &core.Style{Background: colors.Hover()}}
				}
				return core.Style{Background: colors.Background()}
			},
			Children: children,
		}
	}

	syncBadge := core.View{
		Style: core.Style{
			Padding:      core.Symmetric(2, 7),
			CornerRadius: 6,
		},
		StyleFunc: func() core.Style {
			if state.ConflictCount() > 0 {
				return core.Style{Background: ui.TintsOf(cx).Danger()}
			}
			if state.PendingCount() > 0 || state.offline.Get() {
				return core.Style{Background: ui.TintsOf(cx).Warn()}
			}
			return core.Style{Background: ui.TintsOf(cx).Up()}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					if c := state.ConflictCount(); c > 0 {
						return fmt.Sprintf("%d 冲突", c)
					}
					if p := state.PendingCount(); p > 0 {
						return fmt.Sprintf("%d 待同步", p)
					}
					if state.offline.Get() {
						return "离线"
					}
					return "已同步"
				},
				Style: core.Style{FontSize: 11.5, FontWeight: ui.Semibold},
				StyleFunc: func() core.Style {
					if state.ConflictCount() > 0 {
						return core.Style{Color: colors.Danger()}
					}
					if state.PendingCount() > 0 || state.offline.Get() {
						return core.Style{Color: colors.Warn()}
					}
					return core.Style{Color: colors.Up()}
				},
			},
		},
	}

	return v5Page(cx, "settings-page", nil, header,
		smoothRefreshScroll(cx, smoothRefreshScrollOptions{
			RefreshTestID: "settings-refresh",
			ScrollTestID:  "settings-scroll",
			OnRefresh:     func() { state.Refresh(true) },
			Refreshing:    state.refreshing.Get,
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Padding: core.Edges{Top: 0, Right: 0, Bottom: 36, Left: 0},
						Gap:     0,
					},
					Children: []core.Node{
						// Profile Header Band (R12 #2563EB Rounded Square Avatar)
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        12,
								Padding:    core.Edges{Top: 14, Right: 16, Bottom: 14, Left: 16},
							},
							StyleFunc: ui.Filled(colors.Background),
							Children: []core.Node{
								core.View{
									Style: core.Style{
										Width:          core.Pt(44),
										Height:         core.Pt(44),
										CornerRadius:   12,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									},
									StyleFunc: ui.Filled(colors.AccentFill),
									Children: []core.Node{
										core.Text{
											ContentFunc: func() string {
												name := strings.TrimSpace(state.session.Get().User.Username)
												if name == "" {
													return "T"
												}
												runes := []rune(name)
												return strings.ToUpper(string(runes[0]))
											},
											Style:     core.Style{FontSize: 19, FontWeight: ui.Semibold},
											StyleFunc: ui.Colored(colors.OnAccent),
										},
									},
								},
								core.View{
									Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 2},
									Children: []core.Node{
										core.Text{
											ContentFunc: func() string {
												u := state.session.Get().User.Username
												if u == "" {
													return "未登录"
												}
												return u
											},
											MaxLines:  1,
											Style:     core.Style{FontSize: 16.5, FontWeight: ui.Semibold},
											StyleFunc: ui.Colored(colors.Text),
										},
										core.Text{
											ContentFunc: func() string {
												srv := state.session.Get().Server
												if state.offline.Get() {
													return srv + " · 离线"
												}
												return srv + " · 在线"
											},
											MaxLines: 1,
											Style:    core.Style{FontSize: 12},
											StyleFunc: func() core.Style {
												if state.offline.Get() {
													return core.Style{Color: colors.Warn()}
												}
												return core.Style{Color: colors.Up()}
											},
										},
									},
								},
							},
						},

						// 3-Column KPI Strip (今日进度 | 待办任务 | 累计完成)
						core.View{
							Style: core.Style{
								Direction: core.Row,
								Padding:   core.Symmetric(10, 8),
								Borders:   core.Edges{Top: 1, Bottom: 1},
							},
							StyleFunc: func() core.Style {
								return core.Style{
									Background:   colors.Inset(),
									BorderColors: core.EdgeColors{Top: colors.Line(), Bottom: colors.Line()},
								}
							},
							Children: []core.Node{
								kpiCell("今日待办", func() string { return fmt.Sprintf("%d", state.counts.Get().Today) }, colors.Accent, true),
								kpiCell("待办任务", func() string { return fmt.Sprintf("%d", state.counts.Get().All) }, colors.Text, true),
								kpiCell("累计完成", func() string { return fmt.Sprintf("%d", state.counts.Get().Completed) }, colors.Up, false),
							},
						},

						// Inline Appearance Segmented Control Row
						core.View{
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								MinHeight:      core.Pt(46),
								Padding:        core.Symmetric(8, 16),
							},
							StyleFunc: ui.Filled(colors.Background),
							Children: []core.Node{
								core.Text{
									Content:   "外观主题",
									Style:     core.Style{FontSize: 14.5, FontWeight: ui.Medium},
									StyleFunc: ui.Colored(colors.Text),
								},
								core.View{
									Style: core.Style{
										Direction:    core.Row,
										Padding:      core.All(2),
										CornerRadius: 8,
									},
									StyleFunc: ui.Filled(colors.Inset),
									Children: []core.Node{
										themeSegBtn(ThemeLight, "浅色", "theme-light"),
										themeSegBtn(ThemeDark, "深色", "theme-dark"),
										themeSegBtn(ThemeSystem, "系统", "theme-system"),
									},
								},
							},
						},

						// Section: 数据与日历
						sectionStrip(cx, "数据与日历", colors.Muted, nil),
						settingsRow(
							lucide.Tag,
							"分类管理",
							colors.Accent,
							func() string {
								return fmt.Sprintf("%d 个分类", len(state.viewCache.Get().Categories))
							},
							nil,
							false,
							"settings-categories-row",
							func() { nav.Push("categories") },
						),
						insetHairline(cx, 44),
						settingsRow(
							lucide.Cloud,
							"同步与离线队列",
							colors.Warn,
							nil,
							syncBadge,
							false,
							"settings-sync-row",
							func() { nav.Push("sync") },
						),

						// Section: 智能与语音
						sectionStrip(cx, "智能与语音", colors.Muted, nil),
						settingsRow(
							lucide.Mic,
							"豆包语音识别（ASR）",
							func() core.Color { return aiAccentColor(cx) },
							func() string {
								if state.doubaoConfig.Get().Ready() {
									return "已配置 · 长按 + 可语音新建"
								}
								return "未配置"
							},
							nil,
							false,
							"settings-voice-asr-row",
							func() { state.voiceSettingsOpen.Set(true) },
						),
						insetHairline(cx, 44),
						settingsRow(
							lucide.Sparkles,
							"大模型任务解析",
							func() core.Color { return aiAccentColor(cx) },
							func() string {
								if state.aiConfigured.Get() {
									m := state.aiConfig.Get().ModelID
									if m != "" {
										return "已同步 · " + m
									}
									return "已同步"
								}
								return "未配置"
							},
							nil,
							false,
							"settings-voice-ai-row",
							func() { state.voiceSettingsOpen.Set(true) },
						),

						// Section: 账号与安全
						sectionStrip(cx, "账号与安全", colors.Muted, nil),
						settingsRow(lucide.Cloud, "服务地址", colors.Muted, func() string { return state.session.Get().Server }, nil, false, "", nil),
						insetHairline(cx, 44),
						settingsRow(
							lucide.Clock,
							"账户时区",
							colors.Muted,
							func() string {
								tz := state.session.Get().User.Timezone
								if tz == "" {
									return "系统默认"
								}
								return tz
							},
							nil,
							false,
							"",
							nil,
						),
						insetHairline(cx, 44),
						settingsRow(lucide.RefreshCw, "刷新账户与任务", colors.Muted, nil, nil, false, "settings-refresh-row", func() { state.Refresh(false) }),
						insetHairline(cx, 44),
						settingsRow(lucide.LogOut, "退出当前账号", colors.Danger, func() string { return "v0.3.7" }, nil, true, "settings-logout-row", func() { logoutConfirm.Set(true) }),
					},
				},
			},
		}),

		// Logout Confirmation AlertDialog
		ui.AlertDialog{
			Open: logoutConfirm.Get,
			OnOpenChange: func(open bool, _ base.Reason) {
				logoutConfirm.Set(open)
			},
			Title:       "退出登录",
			Description: "退出后将清除本机登录凭据和任务缓存。未同步的本地修改需要先在同步页面处理。",
			TestID:      "settings-logout-dialog",
			Actions: []ui.AlertAction{
				{Text: "取消", Variant: ui.ButtonOutline, Role: core.AlertCancel},
				{
					Text:   "退出登录",
					Color:  colors.Danger,
					Role:   core.AlertDestructive,
					TestID: "settings-logout-confirm",
					OnPress: func() {
						_ = state.Logout()
					},
				},
			},
		},
	)
}
