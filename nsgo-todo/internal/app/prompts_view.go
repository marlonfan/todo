package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"nsgo-todo/internal/api"
	"nsgo-todo/internal/voice"
)

func promptsTab(cx *core.Scope, state *AppState) core.Node {
	nav := base.NewNav(cx, "prompts")
	return nav.Stack(ui.FillRest, func(cx *core.Scope, _ string, _ func() int) base.NavPage {
		return promptsPage(cx, state)
	})
}

func promptsPage(cx *core.Scope, state *AppState) base.NavPage {
	colors := ui.ColorsOf(cx)
	subTab := core.NewSignal(cx, "library") // library | history
	query := core.NewSignal(cx, "")

	// Create/Edit Prompt Sheet State
	editSheetOpen := core.NewSignal(cx, false)
	editPromptID := core.NewSignal(cx, int64(0))
	editTitle := core.NewSignal(cx, "")
	editContent := core.NewSignal(cx, "")

	// Ask AI Sheet & Active Answer Band State
	askSheetOpen := core.NewSignal(cx, false)
	askPromptID := core.NewSignal(cx, int64(0))
	askPromptTitle := core.NewSignal(cx, "")
	askPromptSystem := core.NewSignal(cx, "")
	askInput := core.NewSignal(cx, "")
	asking := core.NewSignal(cx, false)
	answerVisible := core.NewSignal(cx, false)
	answerTitle := core.NewSignal(cx, "")
	answerText := core.NewSignal(cx, "")

	cx.Effect(func() {
		if state.activeTab.Get() == 2 && state.authenticated.Get() && len(state.prompts.GetUntracked()) == 0 {
			state.RefreshPrompts()
		}
	})

	openCreate := func() {
		cx.Batch(func() {
			editPromptID.Set(0)
			editTitle.Set("")
			editContent.Set("")
			editSheetOpen.Set(true)
		})
	}

	openEdit := func(p api.Prompt) {
		cx.Batch(func() {
			editPromptID.Set(p.ID)
			editTitle.Set(p.Title)
			editContent.Set(p.Content)
			editSheetOpen.Set(true)
		})
	}

	openAsk := func(p api.Prompt) {
		cx.Batch(func() {
			askPromptID.Set(p.ID)
			askPromptTitle.Set(p.Title)
			askPromptSystem.Set(p.Content)
			askInput.Set("")
			askSheetOpen.Set(true)
		})
	}

	runAsk := func() {
		input := strings.TrimSpace(askInput.GetUntracked())
		if input == "" {
			state.ToastError("请输入你想向 AI 提问的内容")
			return
		}
		aiCfg := state.aiConfig.GetUntracked()
		if !aiCfg.Ready() {
			state.ToastInfo("请先在「我的 → 大模型任务解析」配置 AI")
			state.voiceSettingsOpen.Set(true)
			return
		}
		pid := askPromptID.GetUntracked()
		pTitle := askPromptTitle.GetUntracked()
		sysPrompt := askPromptSystem.GetUntracked()

		cx.Batch(func() {
			askSheetOpen.Set(false)
			answerVisible.Set(true)
			asking.Set(true)
			answerTitle.Set(pTitle)
			answerText.Set("")
		})

		ctx := state.ctx
		go func() {
			reqCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			defer cancel()
			reply, err := voice.AskLLM(reqCtx, aiCfg, sysPrompt, input)
			state.cx.Post(func() {
				asking.Set(false)
				if err != nil {
					answerText.Set("调用失败：" + err.Error())
					state.ToastError(err.Error())
					return
				}
				answerText.Set(reply)
				state.cx.PlayHaptic(core.HapticSuccess)
				if pid > 0 {
					state.SavePromptHistory(pid, input, reply)
				}
			})
		}()
	}

	filteredPrompts := func() []api.Prompt {
		all := state.prompts.Get()
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		if q == "" {
			return all
		}
		var out []api.Prompt
		for _, p := range all {
			if strings.Contains(strings.ToLower(p.Title), q) || strings.Contains(strings.ToLower(p.Content), q) {
				out = append(out, p)
			}
		}
		return out
	}

	filteredHistory := func() []api.PromptAskHistory {
		all := state.promptHistory.Get()
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		if q == "" {
			return all
		}
		var out []api.PromptAskHistory
		for _, h := range all {
			if strings.Contains(strings.ToLower(h.PromptTitle), q) ||
				strings.Contains(strings.ToLower(h.Input), q) ||
				strings.Contains(strings.ToLower(h.Output), q) {
				out = append(out, h)
			}
		}
		return out
	}

	subTabBtn := func(key, label string, countFn func() int, testID string) core.Node {
		active := func() bool { return subTab.Get() == key }
		return base.Button{
			Label:  label,
			TestID: testID,
			OnPress: func(core.PressEvent) {
				subTab.Set(key)
				cx.PlayHaptic(core.HapticSelection)
			},
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            4,
				Height:         core.Pt(38),
				Padding:        core.Symmetric(0, 14),
			},
			StyleFunc: func() core.Style {
				return core.Style{Active: &core.Style{Background: colors.Hover()}}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 13.5, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{Color: colors.Accent(), FontWeight: ui.Semibold}
						}
						return core.Style{Color: colors.Muted()}
					},
				},
				core.Show{
					When: func() bool { return countFn() > 0 },
					Then: func(*core.Scope) core.Node {
						return core.Text{
							ContentFunc: func() string { return fmt.Sprintf("%d", countFn()) },
							Style:       core.Style{FontSize: 11.5, FontWeight: ui.Medium},
							StyleFunc: func() core.Style {
								if active() {
									return core.Style{Color: colors.Accent()}
								}
								return core.Style{Color: colors.Faint()}
							},
						}
					},
				},
				core.View{
					Style: core.Style{
						Position:     core.Absolute,
						Right:        core.Pt(10),
						Bottom:       core.Pt(0),
						Left:         core.Pt(10),
						Height:       core.Pt(2),
						CornerRadius: 1,
					},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{Background: colors.Accent()}
						}
						return core.Style{Background: core.Transparent}
					},
				},
			},
		}
	}

	header := v5SimpleHeader(cx, "Prompts", nil, nil, nil, []core.Node{
		ui.IconButton{
			Icon:     lucide.RefreshCw,
			Label:    "刷新提示词",
			Size:     32,
			Tint:     colors.Muted,
			Disabled: state.promptsBusy.Get,
			OnPress:  state.RefreshPrompts,
		},
		base.Button{
			Label:  "新建提示词",
			TestID: "prompts-add-btn",
			OnPress: func(core.PressEvent) {
				openCreate()
			},
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				Gap:            4,
				Height:         core.Pt(30),
				Padding:        core.Symmetric(0, 12),
				CornerRadius:   8,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: ui.Filled(colors.AccentFill),
			Children: []core.Node{
				ui.Icon(lucide.Plus, 14, colors.OnAccent),
				core.Text{
					Content:   "新建",
					Style:     core.Style{FontSize: 12.5, FontWeight: ui.Semibold},
					StyleFunc: ui.Colored(colors.OnAccent),
				},
			},
		},
	})

	return v5Page(cx, "prompts-page", nil, header,
		// Sub-tabs: 提示词库 | 历史问答
		core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Height:     core.Pt(38),
				Padding:    core.Symmetric(0, 6),
				Borders:    core.Edges{Bottom: 1},
			},
			StyleFunc: func() core.Style {
				return core.Style{
					Background:   colors.Background(),
					BorderColors: core.EdgeColors{Bottom: colors.Line()},
				}
			},
			Children: []core.Node{
				subTabBtn("library", "提示词库", func() int { return len(state.prompts.Get()) }, "prompts-tab-lib"),
				subTabBtn("history", "历史问答", func() int { return len(state.promptHistory.Get()) }, "prompts-tab-history"),
			},
		},

		// Search Box Row
		core.View{
			Style: core.Style{
				Padding: core.Edges{Top: 8, Right: 16, Bottom: 8, Left: 16},
				Borders: core.Edges{Bottom: 1},
			},
			StyleFunc: func() core.Style {
				return core.Style{
					Background:   colors.Background(),
					BorderColors: core.EdgeColors{Bottom: colors.Line()},
				}
			},
			Children: []core.Node{
				ui.Input{
					Value:       query.Get,
					OnChange:    query.Set,
					Placeholder: "搜索 Prompt 标题或系统提示词...",
					Label:       "搜索提示词",
					TestID:      "prompts-search-input",
					Style:       core.Style{Height: core.Pt(36), FontSize: 13.5, CornerRadius: 8},
				},
			},
		},

		// Scrollable Content
		smoothRefreshScroll(cx, smoothRefreshScrollOptions{
			RefreshTestID: "prompts-refresh",
			ScrollTestID:  "prompts-scroll",
			OnRefresh:     state.RefreshPrompts,
			Refreshing:    state.promptsBusy.Get,
			Children: []core.Node{
				core.View{
					Style: core.Style{Padding: core.Edges{Bottom: 36}},
					Children: []core.Node{
						// Sky-Blue #F0F9FF Active AI Response Band
						core.Show{
							When: answerVisible.Get,
							Then: func(*core.Scope) core.Node {
								return core.View{
									TestID: "prompts-answer-band",
									Style: core.Style{
										Padding: core.Edges{Top: 12, Right: 16, Bottom: 12, Left: 16},
										Gap:     8,
										Borders: core.Edges{Bottom: 1},
									},
									StyleFunc: func() core.Style {
										return core.Style{
											Background:   aiSoftColor(cx),
											BorderColors: core.EdgeColors{Bottom: ui.Alpha(aiAccentColor(cx), 0.25)},
										}
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
											Children: []core.Node{
												core.View{
													Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
													Children: []core.Node{
														ui.Icon(lucide.Sparkles, 14, func() core.Color { return aiAccentColor(cx) }),
														core.Text{
															ContentFunc: func() string {
																if asking.Get() {
																	return answerTitle.Get() + " · 正在生成..."
																}
																return answerTitle.Get() + " · AI 回复"
															},
															Style:     core.Style{FontSize: 13, FontWeight: ui.Semibold},
															StyleFunc: ui.Colored(func() core.Color { return aiAccentColor(cx) }),
														},
													},
												},
												base.Button{
													Label:   "收起回复",
													OnPress: func(core.PressEvent) { answerVisible.Set(false) },
													Style:   core.Style{Padding: core.Symmetric(2, 6)},
													Children: []core.Node{
														ui.Icon(lucide.X, 14, colors.Muted),
													},
												},
											},
										},
										core.Show{
											When: asking.Get,
											Then: func(*core.Scope) core.Node {
												return core.View{
													Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 0)},
													Children: []core.Node{
														ui.Spinner{},
														core.Text{
															Content:   "大模型正在思考中...",
															Style:     core.Style{FontSize: 13},
															StyleFunc: ui.Colored(colors.Muted),
														},
													},
												}
											},
											Else: func(*core.Scope) core.Node {
												return core.View{
													Style: core.Style{Gap: 10},
													Children: []core.Node{
														ui.TextView{
															MarkdownFunc: answerText.Get,
															OpenLinks:    true,
															Selectable:   true,
														},
														core.View{
															Style: core.Style{Direction: core.Row, Gap: 8, JustifyContent: core.JustifyEnd},
															Children: []core.Node{
																base.Button{
																	Label: "转为任务",
																	OnPress: func(core.PressEvent) {
																		txt := strings.TrimSpace(answerText.GetUntracked())
																		if txt != "" {
																			_, _ = state.CreateTask(answerTitle.GetUntracked()+" 整理", txt, 0, nil, nil, false, nil)
																		}
																	},
																	Style: core.Style{
																		Padding:      core.Symmetric(5, 10),
																		CornerRadius: 6,
																		BorderWidth:  1,
																	},
																	StyleFunc: func() core.Style {
																		return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
																	},
																	Children: []core.Node{
																		core.Text{
																			Content:   "转为待办",
																			Style:     core.Style{FontSize: 12, FontWeight: ui.Medium},
																			StyleFunc: ui.Colored(colors.Text),
																		},
																	},
																},
																base.Button{
																	Label: "继续提问",
																	OnPress: func(core.PressEvent) {
																		askSheetOpen.Set(true)
																	},
																	Style: core.Style{
																		Padding:      core.Symmetric(5, 10),
																		CornerRadius: 6,
																	},
																	StyleFunc: ui.Filled(func() core.Color { return aiAccentColor(cx) }),
																	Children: []core.Node{
																		core.Text{
																			Content:   "继续提问",
																			Style:     core.Style{FontSize: 12, FontWeight: ui.Medium},
																			StyleFunc: ui.Colored(colors.OnAccent),
																		},
																	},
																},
															},
														},
													},
												}
											},
										},
									},
								}
							},
						},

						// Tab Content: Prompt Library vs History
						core.Show{
							When: func() bool { return subTab.Get() == "library" },
							Then: func(cx *core.Scope) core.Node {
								return core.Dynamic(func(cx *core.Scope) core.Node {
									list := filteredPrompts()
									if len(list) == 0 {
										return core.View{
											TestID: "prompts-empty",
											Style: core.Style{
												Padding:        core.Symmetric(48, 24),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Gap:            10,
											},
											Children: []core.Node{
												ui.Icon(lucide.Sparkles, 32, colors.Faint),
												core.Text{
													Content:   "还没有保存的 Prompt 模板",
													Style:     core.Style{FontSize: 15, FontWeight: ui.Medium},
													StyleFunc: ui.Colored(colors.Text),
												},
												core.Text{
													Content:   "创建常用系统提示词（如周报总结、任务拆解、邮件润色），随时一键向 AI 提问",
													Style:     core.Style{FontSize: 12.5, LineHeight: 18, TextAlign: core.TextAlignCenter},
													StyleFunc: ui.Colored(colors.Muted),
												},
												ui.Button{
													Text:    "新建提示词",
													Icon:    lucide.Plus,
													Variant: ui.ButtonPrimary,
													OnPress: openCreate,
													Style:   core.Style{Height: core.Pt(38), CornerRadius: 8},
												},
											},
										}
									}

									nodes := []core.Node{
										sectionStrip(cx, fmt.Sprintf("常用提示词 · %d", len(list)), colors.Muted, nil),
									}
									for _, p := range list {
										pr := p
										nodes = append(nodes, base.Button{
											Label: pr.Title,
											OnPress: func(core.PressEvent) {
												openEdit(pr)
											},
											Style: core.Style{
												Direction:  core.Row,
												AlignItems: core.AlignCenter,
												Gap:        10,
												Padding:    core.Edges{Top: 11, Right: 16, Bottom: 11, Left: 16},
												Borders:    core.Edges{Bottom: 1},
											},
											StyleFunc: func() core.Style {
												return core.Style{
													Background:   colors.Background(),
													BorderColors: core.EdgeColors{Bottom: colors.Line()},
													Active:       &core.Style{Background: colors.Hover()},
												}
											},
											Children: []core.Node{
												core.View{
													Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 3},
													Children: []core.Node{
														core.Text{
															Content:   pr.Title,
															MaxLines:  1,
															Style:     core.Style{FontSize: 14.5, FontWeight: ui.Semibold},
															StyleFunc: ui.Colored(colors.Text),
														},
														core.Text{
															Content:   strings.ReplaceAll(strings.TrimSpace(pr.Content), "\n", " "),
															MaxLines:  1,
															Style:     core.Style{FontSize: 12},
															StyleFunc: ui.Colored(colors.Muted),
														},
													},
												},
												base.Button{
													Label:  "提问 " + pr.Title,
													TestID: fmt.Sprintf("prompt-ask-%d", pr.ID),
													OnPress: func(core.PressEvent) {
														openAsk(pr)
													},
													Style: core.Style{
														Padding:      core.Symmetric(5, 11),
														CornerRadius: 6,
													},
													StyleFunc: func() core.Style { return core.Style{Background: accentSoftColor(cx)} },
													Children: []core.Node{
														core.Text{
															Content:   "提问",
															Style:     core.Style{FontSize: 12, FontWeight: ui.Semibold},
															StyleFunc: ui.Colored(colors.Accent),
														},
													},
												},
											},
										})
									}
									return core.View{Children: nodes}
								})
							},
							Else: func(cx *core.Scope) core.Node {
								return core.Dynamic(func(cx *core.Scope) core.Node {
									hist := filteredHistory()
									if len(hist) == 0 {
										return core.View{
											Style: core.Style{
												Padding:        core.Symmetric(48, 24),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Gap:            8,
											},
											Children: []core.Node{
												ui.Icon(lucide.MessageCircle, 30, colors.Faint),
												core.Text{
													Content:   "暂无历史问答记录",
													Style:     core.Style{FontSize: 14.5, FontWeight: ui.Medium},
													StyleFunc: ui.Colored(colors.Muted),
												},
											},
										}
									}
									nodes := []core.Node{
										sectionStrip(cx, fmt.Sprintf("问答记录 · %d", len(hist)), colors.Muted, nil),
									}
									for _, h := range hist {
										item := h
										nodes = append(nodes, base.Button{
											Label: item.PromptTitle + " " + item.Input,
											OnPress: func(core.PressEvent) {
												cx.Batch(func() {
													answerTitle.Set(item.PromptTitle)
													answerText.Set(item.Output)
													asking.Set(false)
													answerVisible.Set(true)
												})
											},
											Style: core.Style{
												Direction:  core.Row,
												AlignItems: core.AlignCenter,
												Gap:        10,
												Padding:    core.Edges{Top: 11, Right: 12, Bottom: 11, Left: 16},
												Borders:    core.Edges{Bottom: 1},
											},
											StyleFunc: func() core.Style {
												return core.Style{
													Background:   colors.Background(),
													BorderColors: core.EdgeColors{Bottom: colors.Line()},
													Active:       &core.Style{Background: colors.Hover()},
												}
											},
											Children: []core.Node{
												core.View{
													Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 3},
													Children: []core.Node{
														core.View{
															Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
															Children: []core.Node{
																core.Text{
																	Content:   item.PromptTitle,
																	MaxLines:  1,
																	Style:     core.Style{FontSize: 13.5, FontWeight: ui.Semibold, FlexGrow: 1, FlexShrink: 1},
																	StyleFunc: ui.Colored(colors.Accent),
																},
																core.Text{
																	Content:   item.CreatedAt.In(state.location()).Format("01-02 15:04"),
																	Style:     core.Style{FontSize: 11},
																	StyleFunc: ui.Colored(colors.Faint),
																},
															},
														},
														core.Text{
															Content:   strings.ReplaceAll(strings.TrimSpace(item.Input), "\n", " "),
															MaxLines:  2,
															Style:     core.Style{FontSize: 13},
															StyleFunc: ui.Colored(colors.Text),
														},
													},
												},
												ui.IconButton{
													Icon:    lucide.Trash,
													Label:   "删除记录",
													Size:    30,
													Tint:    colors.Faint,
													OnPress: func() { state.DeletePromptHistory(item.ID) },
												},
											},
										})
									}
									return core.View{Children: nodes}
								})
							},
						},
					},
				},
			},
		}),

		// Create / Edit Prompt Keyboard-Safe Sheet
		v5Sheet(cx, editSheetOpen.Get, func() { editSheetOpen.Set(false) },
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if editPromptID.Get() == 0 {
										return "新建提示词"
									}
									return "编辑提示词"
								},
								Style:     core.Style{FontSize: 16, FontWeight: ui.Semibold},
								StyleFunc: ui.Colored(colors.Text),
							},
							core.Show{
								When: func() bool { return editPromptID.Get() > 0 },
								Then: func(*core.Scope) core.Node {
									return base.Button{
										Label: "删除提示词",
										OnPress: func(core.PressEvent) {
											id := editPromptID.GetUntracked()
											editSheetOpen.Set(false)
											state.DeletePrompt(id)
										},
										Style: core.Style{Padding: core.Symmetric(4, 8)},
										Children: []core.Node{
											core.Text{Content: "删除", Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: ui.Colored(colors.Danger)},
										},
									}
								},
							},
						},
					},
					ui.Input{
						Value:       editTitle.Get,
						OnChange:    editTitle.Set,
						Placeholder: "提示词标题（例如：周报总编助手）",
						TestID:      "prompt-title-input",
						AutoFocus:   true,
						Style:       core.Style{Height: core.Pt(42), FontSize: 14.5, CornerRadius: 8},
					},
					ui.Input{
						Value:       editContent.Get,
						OnChange:    editContent.Set,
						Placeholder: "输入 System Prompt 指令...",
						Multiline:   true,
						TestID:      "prompt-content-input",
						Style:       core.Style{MinHeight: core.Pt(96), FontSize: 13.5, CornerRadius: 8},
					},
					ui.Button{
						Text:    "保存提示词",
						Variant: ui.ButtonPrimary,
						Busy:    state.promptsBusy.Get,
						TestID:  "prompt-save-btn",
						OnPress: func() {
							state.SavePrompt(editPromptID.GetUntracked(), editTitle.GetUntracked(), editContent.GetUntracked(), func(ok bool) {
								if ok {
									editSheetOpen.Set(false)
								}
							})
						},
						Style: core.Style{Width: core.Pct(100), Height: core.Pt(42), CornerRadius: 10},
					},
				},
			},
		),

		// Ask Prompt Keyboard-Safe Sheet
		v5Sheet(cx, askSheetOpen.Get, func() { askSheetOpen.Set(false) },
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return "提问 · " + askPromptTitle.Get() },
						Style:       core.Style{FontSize: 16, FontWeight: ui.Semibold},
						StyleFunc:   ui.Colored(colors.Text),
					},
					ui.Input{
						Value:       askInput.Get,
						OnChange:    askInput.Set,
						Placeholder: "输入需要 AI 处理的内容或问题...",
						Multiline:   true,
						AutoFocus:   true,
						TestID:      "prompt-ask-input",
						Style:       core.Style{MinHeight: core.Pt(84), FontSize: 14, CornerRadius: 8},
					},
					ui.Button{
						Text:    "发送给 AI",
						Icon:    lucide.Sparkles,
						Variant: ui.ButtonPrimary,
						TestID:  "prompt-ask-send",
						OnPress: runAsk,
						Style:   core.Style{Width: core.Pct(100), Height: core.Pt(42), CornerRadius: 10},
					},
				},
			},
		),
	)
}
