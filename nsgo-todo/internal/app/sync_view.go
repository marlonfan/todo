package app

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"nsgo-todo/internal/storage"
)

func syncTab(cx *core.Scope, state *AppState) core.Node {
	nav := base.NewNav(cx, "sync")
	return nav.Stack(ui.FillRest, func(cx *core.Scope, _ string, _ func() int) base.NavPage {
		return syncPage(cx, state, nil)
	})
}

func syncPage(cx *core.Scope, state *AppState, onBack func()) base.NavPage {
	colors := ui.ColorsOf(cx)

	header := v5SimpleHeader(cx, "同步中心", nil, onBack, nil, []core.Node{
		ui.IconButton{
			Icon:     lucide.RefreshCw,
			Label:    "立即同步",
			TestID:   "sync-refresh-icon",
			Size:     34,
			Tint:     colors.Muted,
			Disabled: state.syncing.Get,
			OnPress:  func() { state.Refresh(false) },
		},
	})

	statBox := func(label string, valueFn func() string, tintFn func() core.Color) core.Node {
		return core.View{
			Style: core.Style{
				FlexGrow:     1,
				FlexBasis:    core.Pt(0),
				Padding:      core.Symmetric(10, 8),
				CornerRadius: 8,
				BorderWidth:  1,
				AlignItems:   core.AlignCenter,
				Gap:          3,
			},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: valueFn,
					Style:       core.Style{FontSize: 19, FontWeight: ui.Semibold},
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

	return v5Page(cx, "sync-page", onBack, header,
		core.View{
			Style: ui.FillRest,
			Children: []core.Node{
				smoothRefreshScroll(cx, smoothRefreshScrollOptions{
					RefreshTestID: "sync-refresh",
					ScrollTestID:  "sync-scroll",
					OnRefresh:     func() { state.Refresh(true) },
					Refreshing:    state.refreshing.Get,
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Padding: core.Edges{Top: 0, Right: 0, Bottom: 24, Left: 0},
								Gap:     0,
							},
							Children: []core.Node{
								// Full-Bleed Sync Summary Band
								core.View{
									Style: core.Style{
										Padding: core.Edges{Top: 14, Right: 16, Bottom: 16, Left: 16},
										Gap:     14,
										Borders: core.Edges{Bottom: 1},
									},
									StyleFunc: func() core.Style {
										return core.Style{
											Background:   colors.Background(),
											BorderColors: core.EdgeColors{Bottom: colors.Line()},
										}
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
											Children: []core.Node{
												core.View{
													Style: core.Style{
														Width:          core.Pt(36),
														Height:         core.Pt(36),
														CornerRadius:   10,
														AlignItems:     core.AlignCenter,
														JustifyContent: core.JustifyCenter,
													},
													StyleFunc: func() core.Style {
														if state.offline.Get() || state.ConflictCount() > 0 {
															return core.Style{Background: ui.TintsOf(cx).Warn()}
														}
														return core.Style{Background: ui.TintsOf(cx).Up()}
													},
													Children: []core.Node{
														core.Show{
															When: state.offline.Get,
															Then: func(*core.Scope) core.Node {
																return ui.Icon(lucide.CloudOff, 18, colors.Warn)
															},
															Else: func(*core.Scope) core.Node {
																return ui.Icon(lucide.Cloud, 18, colors.Up)
															},
														},
													},
												},
												core.View{
													Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 2},
													Children: []core.Node{
														core.Text{
															ContentFunc: func() string {
																if state.syncing.Get() {
																	return "正在同步..."
																}
																if c := state.ConflictCount(); c > 0 {
																	return fmt.Sprintf("需要处理 %d 项版本冲突", c)
																}
																if state.offline.Get() {
																	return "离线模式"
																}
																if state.PendingCount() > 0 {
																	return "有待提交的本地修改"
																}
																return "所有数据已同步"
															},
															Style:     core.Style{FontSize: 15, FontWeight: ui.Semibold},
															StyleFunc: ui.Colored(colors.Text),
														},
														core.Text{
															ContentFunc: func() string {
																t := state.lastSyncAt.Get()
																if t.IsZero() {
																	return state.session.Get().Server
																}
																return fmt.Sprintf("最近拉取: %s · %s", t.In(state.location()).Format("15:04"), state.session.Get().Server)
															},
															MaxLines:  1,
															Style:     core.Style{FontSize: 12},
															StyleFunc: ui.Colored(colors.Muted),
														},
													},
												},
											},
										},

										// 3-Column Metrics
										core.View{
											Style: core.Style{Direction: core.Row, Gap: 8},
											Children: []core.Node{
												statBox("待提交", func() string { return fmt.Sprintf("%d", state.PendingCount()) }, colors.Accent),
												statBox("409 冲突", func() string { return fmt.Sprintf("%d", state.ConflictCount()) }, func() core.Color {
													if state.ConflictCount() > 0 {
														return colors.Danger()
													}
													return colors.Muted()
												}),
												statBox("本地缓存", func() string { return fmt.Sprintf("%d", len(state.projectedTasks.Get())) }, colors.Text),
											},
										},

										core.Show{
											When: func() bool { return state.syncError.Get() != "" },
											Then: func(*core.Scope) core.Node {
												return core.View{
													Style: core.Style{
														Padding:      core.Symmetric(8, 10),
														CornerRadius: 8,
														BorderWidth:  1,
													},
													StyleFunc: func() core.Style {
														return core.Style{
															Background:  ui.TintsOf(cx).Danger(),
															BorderColor: ui.Alpha(colors.Danger(), 0.25),
														}
													},
													Children: []core.Node{
														core.Text{
															ContentFunc: state.syncError.Get,
															Style:       core.Style{FontSize: 12.5, LineHeight: 18},
															StyleFunc:   ui.Colored(colors.Danger),
														},
													},
												}
											},
										},
									},
								},

								// Task Outbox Queue Section
								core.Show{
									When: func() bool { return len(state.cache.Get().Outbox) > 0 },
									Then: func(*core.Scope) core.Node {
										return core.View{
											Style: core.Style{Gap: 0},
											Children: []core.Node{
												sectionStrip(cx, fmt.Sprintf("待同步队列 · %d", len(state.cache.Get().Outbox)), colors.Muted, nil),
												core.Each(
													func() []storage.Mutation { return state.cache.Get().Outbox },
													func(op storage.Mutation) string { return op.ID },
													func(cx *core.Scope, op func() storage.Mutation, _ func() int) core.Node {
														return taskMutationCard(cx, state, op)
													},
												),
											},
										}
									},
								},

								// Category Outbox Queue Section
								core.Show{
									When: func() bool { return len(state.cache.Get().CategoryOutbox) > 0 },
									Then: func(*core.Scope) core.Node {
										return core.View{
											Style: core.Style{Gap: 0},
											Children: []core.Node{
												sectionStrip(cx, "待同步分类队列", colors.Muted, nil),
												core.Each(
													func() []storage.CategoryMutation { return state.cache.Get().CategoryOutbox },
													func(op storage.CategoryMutation) string { return op.ID },
													func(cx *core.Scope, op func() storage.CategoryMutation, _ func() int) core.Node {
														return categoryMutationCard(cx, state, op)
													},
												),
											},
										}
									},
								},

								// Clean State Message (frameless on #FFFFFF)
								core.Show{
									When: func() bool { return state.PendingCount() == 0 },
									Then: func(*core.Scope) core.Node {
										return core.View{
											Style: core.Style{
												Padding:        core.Symmetric(42, 24),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Gap:            8,
											},
											Children: []core.Node{
												ui.Icon(lucide.Check, 24, colors.Up),
												core.Text{
													Content:   "队列为空，离线修改会在联网后自动提交",
													Style:     core.Style{FontSize: 13, TextAlign: core.TextAlignCenter},
													StyleFunc: ui.Colored(colors.Muted),
												},
											},
										}
									},
								},
							},
						},
					},
				}),

				// Sticky Full-Width Bottom Sync Button
				core.View{
					Style: core.Style{
						Padding:    core.Edges{Top: 10, Right: 16, Bottom: 12, Left: 16},
						PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea},
						Borders:    core.Edges{Top: 1},
					},
					StyleFunc: func() core.Style {
						return core.Style{
							Background:   colors.Background(),
							BorderColors: core.EdgeColors{Top: colors.Line()},
						}
					},
					Children: []core.Node{
						ui.Button{
							Text:    "立即同步并校验",
							Icon:    lucide.RefreshCw,
							Variant: ui.ButtonPrimary,
							Busy:    state.syncing.Get,
							TestID:  "sync-now-btn",
							OnPress: func() { state.Refresh(false) },
							Style:   core.Style{Width: core.Pct(100), Height: core.Pt(44), CornerRadius: 10},
						},
					},
				},
			},
		},
	)
}

func taskMutationCard(cx *core.Scope, state *AppState, op func() storage.Mutation) core.Node {
	colors := ui.ColorsOf(cx)
	m := op()
	title := m.Local.Title
	if title == "" {
		title = m.Base.Title
	}
	if title == "" {
		title = fmt.Sprintf("任务 #%d", m.TaskID)
	}
	actionLabel := map[string]string{
		"POST":   "新建",
		"PUT":    "更新",
		"PATCH":  "状态更新",
		"DELETE": "删除",
	}[m.Method]
	if actionLabel == "" {
		actionLabel = m.Method
	}

	badgeText := "待同步"
	badgeVariant := ui.BadgeWarn
	if m.State == "conflict" {
		badgeText = "版本冲突"
		badgeVariant = ui.BadgeDanger
	} else if m.State == "rejected" {
		badgeText = "已拒绝"
		badgeVariant = ui.BadgeDanger
	}

	return core.View{
		Style: core.Style{
			Padding: core.Edges{Top: 12, Right: 16, Bottom: 12, Left: 16},
			Gap:     8,
			Borders: core.Edges{Bottom: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   colors.Background(),
				BorderColors: core.EdgeColors{Bottom: colors.Line()},
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Position: core.Absolute,
					Top:      core.Pt(0),
					Bottom:   core.Pt(0),
					Left:     core.Pt(0),
					Width:    core.Pt(3),
				},
				StyleFunc: func() core.Style {
					if m.State == "conflict" || m.State == "rejected" {
						return core.Style{Background: colors.Danger()}
					}
					return core.Style{Background: colors.Warn()}
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.Text{
						Content:   fmt.Sprintf("[%s] %s", actionLabel, title),
						MaxLines:  1,
						Style:     core.Style{FontSize: 14, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: 1},
						StyleFunc: ui.Colored(colors.Text),
					},
					ui.Badge{Text: badgeText, Variant: badgeVariant},
				},
			},
			core.Show{
				When: func() bool { return op().State == "conflict" },
				Then: func(*core.Scope) core.Node {
					curOp := op()
					return core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									FlexGrow:     1,
									FlexBasis:    core.Pt(0),
									Padding:      core.All(10),
									CornerRadius: 8,
									BorderWidth:  1,
									Gap:          3,
								},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
								},
								Children: []core.Node{
									core.Text{Content: "服务器版本", Style: core.Style{FontSize: 11}, StyleFunc: ui.Colored(colors.Muted)},
									core.Text{Content: curOp.Base.Title, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold}, StyleFunc: ui.Colored(colors.Text)},
									core.Text{Content: fmt.Sprintf("Revision #%d", curOp.Revision), Style: core.Style{FontSize: 11}, StyleFunc: ui.Colored(colors.Faint)},
								},
							},
							core.View{
								Style: core.Style{
									FlexGrow:     1,
									FlexBasis:    core.Pt(0),
									Padding:      core.All(10),
									CornerRadius: 8,
									BorderWidth:  1,
									Gap:          3,
								},
								StyleFunc: func() core.Style {
									return core.Style{Background: accentSoftColor(cx), BorderColor: colors.Accent()}
								},
								Children: []core.Node{
									core.Text{Content: "我的修改 ✓", Style: core.Style{FontSize: 11, FontWeight: ui.Medium}, StyleFunc: ui.Colored(colors.Accent)},
									core.Text{Content: curOp.Local.Title, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold}, StyleFunc: ui.Colored(colors.Accent)},
									core.Text{Content: "本地待覆盖", Style: core.Style{FontSize: 11}, StyleFunc: ui.Colored(colors.Accent)},
								},
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return op().Failure != "" },
				Then: func(*core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return op().Failure },
						Style:       core.Style{FontSize: 12, LineHeight: 17},
						StyleFunc:   ui.Colored(colors.Danger),
					}
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 8},
				Children: []core.Node{
					core.Show{
						When: func() bool { return op().State == "conflict" },
						Then: func(*core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
								Children: []core.Node{
									ui.Button{
										Text:    "以本地覆盖",
										Variant: ui.ButtonPrimary,
										Size:    ui.SizeSmall,
										OnPress: func() { state.ResolveConflictOverwrite(op().ID) },
										Style:   core.Style{Width: core.Pct(100), CornerRadius: 8},
									},
								},
							}
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
						Children: []core.Node{
							ui.Button{
								Text:    "保留服务器",
								Variant: ui.ButtonOutline,
								Size:    ui.SizeSmall,
								OnPress: func() { state.DiscardTaskMutations(op().TaskID) },
								Style:   core.Style{Width: core.Pct(100), CornerRadius: 8},
							},
						},
					},
				},
			},
		},
	}
}

func categoryMutationCard(cx *core.Scope, state *AppState, op func() storage.CategoryMutation) core.Node {
	colors := ui.ColorsOf(cx)
	m := op()
	name := m.Local.Name
	if name == "" {
		name = m.Base.Name
	}
	return core.View{
		Style: core.Style{
			Padding: core.Edges{Top: 12, Right: 16, Bottom: 12, Left: 16},
			Gap:     8,
			Borders: core.Edges{Bottom: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   colors.Background(),
				BorderColors: core.EdgeColors{Bottom: colors.Line()},
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Position: core.Absolute,
					Top:      core.Pt(0),
					Bottom:   core.Pt(0),
					Left:     core.Pt(0),
					Width:    core.Pt(3),
				},
				StyleFunc: ui.Filled(colors.Warn),
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.Text{
						Content:   fmt.Sprintf("[%s] %s", m.Method, name),
						MaxLines:  1,
						Style:     core.Style{FontSize: 14, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: 1},
						StyleFunc: ui.Colored(colors.Text),
					},
					ui.Badge{Text: "待同步", Variant: ui.BadgeWarn},
				},
			},
			core.Show{
				When: func() bool { return op().Failure != "" },
				Then: func(*core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return op().Failure },
						Style:       core.Style{FontSize: 12, LineHeight: 17},
						StyleFunc:   ui.Colored(colors.Danger),
					}
				},
			},
			ui.Button{
				Text:    "放弃分类修改",
				Variant: ui.ButtonOutline,
				Size:    ui.SizeSmall,
				OnPress: func() { state.DiscardCategoryMutation(op().CategoryID) },
			},
		},
	}
}
