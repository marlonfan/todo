package app

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"nsgo-todo/internal/api"
	"nsgo-todo/internal/domain"
)

type taskRouteKind int

const (
	routeTaskList taskRouteKind = iota
	routeTaskDetail
	routeTaskCreate
)

type taskRoute struct {
	kind   taskRouteKind
	taskID int64
	draft  taskDraftSeed
}

type taskDraftSeed struct {
	title       string
	priority    int
	dueDate     *time.Time
	categoryIDs []int64
}

func tasksTab(cx *core.Scope, state *AppState) core.Node {
	nav := base.NewNav(cx, taskRoute{kind: routeTaskList})

	// Hide bottom tab bar and close drawer whenever a detail/create page is pushed.
	cx.Effect(func() {
		inDetail := nav.Depth() > 0
		if state.activeTab.Get() == 0 {
			state.hideTabBar.Set(inDetail)
		}
		if inDetail && state.drawerOpen.GetUntracked() {
			state.drawerOpen.Set(false)
		}
	})

	return nav.Stack(ui.FillRest, func(cx *core.Scope, route taskRoute, depth func() int) base.NavPage {
		switch route.kind {
		case routeTaskDetail:
			return taskDetailPage(cx, state, nav, route.taskID, false, taskDraftSeed{})
		case routeTaskCreate:
			return taskDetailPage(cx, state, nav, 0, true, route.draft)
		default:
			return taskListPage(cx, state, nav)
		}
	})
}

func taskListPage(cx *core.Scope, state *AppState, nav *base.Nav[taskRoute]) base.NavPage {
	colors := ui.ColorsOf(cx)
	quickOpen := core.NewSignal(cx, false)
	quickTitle := core.NewSignal(cx, "")
	quickDatePreset := core.NewSignal(cx, "today") // none | today | tomorrow | next_week
	quickPriority := core.NewSignal(cx, 0)
	quickCatIDs := core.NewSignalFunc(cx, []int64(nil), nil)
	vc := newVoiceController(cx, state)
	fabScale := core.NewAnimatedValue(cx, 1)

	fabRotate := core.NewAnimatedValue(cx, 0)
	cx.Effect(func() {
		target := 0.0
		if quickOpen.Get() {
			target = 45
		}
		if cx.Env().ReduceMotion() {
			fabRotate.Set(target)
			return
		}
		cx.StartAnimation(core.Spring(fabRotate, target, core.SpringConfig{Stiffness: 340, Damping: 22}), nil)
	})

	openQuickAdd := func() {
		preset := "none"
		if state.selectedCategoryID.GetUntracked() == 0 && state.filter.GetUntracked() == domain.FilterToday {
			preset = "today"
		}
		var cats []int64
		if cid := state.selectedCategoryID.GetUntracked(); cid != 0 {
			cats = []int64{cid}
		}
		cx.Batch(func() {
			quickDatePreset.Set(preset)
			quickCatIDs.Set(cats)
			quickOpen.Set(true)
		})
		cx.PlayHaptic(core.HapticLight)
	}

	resolvePresetDue := func(preset string) (*time.Time, bool) {
		loc := state.locationUntracked()
		now := state.now().In(loc)
		y, m, d := now.Date()
		switch preset {
		case "today":
			t := time.Date(y, m, d, 0, 0, 0, 0, loc)
			return &t, true
		case "tomorrow":
			t := time.Date(y, m, d, 0, 0, 0, 0, loc).AddDate(0, 0, 1)
			return &t, true
		case "next_week":
			t := time.Date(y, m, d, 0, 0, 0, 0, loc).AddDate(0, 0, 7)
			return &t, true
		default:
			return nil, false
		}
	}

	submitQuickAdd := func() {
		title := strings.TrimSpace(quickTitle.GetUntracked())
		if title == "" {
			state.ToastError("请输入任务标题")
			return
		}
		due, allDay := resolvePresetDue(quickDatePreset.GetUntracked())
		_, err := state.CreateTask(title, "", quickPriority.GetUntracked(), due, nil, allDay, quickCatIDs.GetUntracked())
		if err == nil {
			cx.Batch(func() {
				quickTitle.Set("")
				quickPriority.Set(0)
				quickOpen.Set(false)
			})
		}
	}

	headerTitle := func() string {
		if cid := state.selectedCategoryID.Get(); cid != 0 {
			for _, cat := range state.viewCache.Get().Categories {
				if cat.ID == cid {
					if cat.Emoji != "" {
						return cat.Emoji + " " + cat.Name
					}
					return cat.Name
				}
			}
		}
		return domain.FilterLabel(state.filter.Get())
	}

	todayCompletedOpen := core.NewSignal(cx, true)

	todayCompletedTasks := func() []api.Task {
		if state.selectedCategoryID.Get() != 0 || state.filter.Get() != domain.FilterToday || strings.TrimSpace(state.searchQuery.Get()) != "" {
			return nil
		}
		loc := state.location()
		now := state.now().In(loc)
		y, m, d := now.Date()
		var done []api.Task
		for _, t := range state.projectedTasks.Get() {
			if t.Status != "completed" {
				continue
			}
			ref := t.CompletedAt
			if ref == nil {
				ref = domain.EffectiveDate(t)
			}
			if ref == nil {
				continue
			}
			rLoc := ref.In(loc)
			if rLoc.Year() == y && rLoc.Month() == m && rLoc.Day() == d {
				done = append(done, t)
			}
		}
		return done
	}

	header := core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        6,
			MinHeight:  core.Pt(46),
			Padding:    core.Edges{Top: 4, Right: 12, Bottom: 4, Left: 10},
		},
		StyleFunc: ui.Filled(colors.Background),
		Children: []core.Node{
			ui.IconButton{
				Icon:   lucide.Menu,
				Label:  "打开侧边栏",
				TestID: "tasks-drawer-btn",
				Size:   34,
				Tint:   colors.Text,
				OnPress: func() {
					state.drawerOpen.Set(true)
					cx.PlayHaptic(core.HapticLight)
				},
			},
			core.Text{
				ContentFunc: headerTitle,
				MaxLines:    1,
				Role:        core.RoleHeader,
				Style:       core.Style{FontSize: 18, FontWeight: ui.Semibold},
				StyleFunc:   ui.Colored(colors.Text),
			},
			core.Show{
				When: func() bool {
					return state.selectedCategoryID.Get() == 0 && state.filter.Get() == domain.FilterToday
				},
				Then: func(*core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string {
							now := state.now().In(state.location())
							weekdays := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
							return fmt.Sprintf("%d月%d日 %s", int(now.Month()), now.Day(), weekdays[now.Weekday()])
						},
						MaxLines:  1,
						Style:     core.Style{FontSize: 12, FontWeight: ui.Medium, Margin: core.Edges{Top: 1}},
						StyleFunc: ui.Colored(colors.Muted),
					}
				},
			},
			core.View{
				Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Margin: core.Edges{Left: 2, Top: 1}},
				StyleFunc: func() core.Style {
					if state.ConflictCount() > 0 {
						return core.Style{Background: colors.Danger()}
					}
					if state.offline.Get() || state.PendingCount() > 0 {
						return core.Style{Background: colors.Warn()}
					}
					return core.Style{Background: colors.Up()}
				},
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			// Today progress pill (completed / total)
			core.Show{
				When: func() bool {
					return state.selectedCategoryID.Get() == 0 && state.filter.Get() == domain.FilterToday
				},
				Then: func(*core.Scope) core.Node {
					return base.Button{
						Label: "今日完成进度",
						OnPress: func(core.PressEvent) {
							todayCompletedOpen.Set(!todayCompletedOpen.GetUntracked())
						},
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							Gap:            4,
							Height:         core.Pt(24),
							Padding:        core.Symmetric(0, 8),
							CornerRadius:   12,
							JustifyContent: core.JustifyCenter,
						},
						StyleFunc: func() core.Style { return core.Style{Background: accentSoftColor(cx)} },
						Children: []core.Node{
							ui.Icon(lucide.CircleCheck, 12, colors.Accent),
							core.Text{
								ContentFunc: func() string {
									done := len(todayCompletedTasks())
									active := state.counts.Get().Today
									return fmt.Sprintf("%d/%d", done, done+active)
								},
								Style:     core.Style{FontSize: 11.5, FontWeight: ui.Semibold},
								StyleFunc: ui.Colored(colors.Accent),
							},
						},
					}
				},
			},
			ui.IconButton{
				Icon:     lucide.Search,
				Label:    "搜索任务",
				TestID:   "tasks-search-toggle",
				Size:     32,
				Tint:     colors.Text,
				Selected: state.searchOpen.Get,
				OnPress: func() {
					open := !state.searchOpen.GetUntracked()
					cx.Batch(func() {
						state.searchOpen.Set(open)
						if !open {
							state.searchQuery.Set("")
						}
					})
				},
			},
			base.Button{
				Label:    "同步任务",
				TestID:   "tasks-sync-btn",
				Disabled: state.syncing.Get,
				OnPress:  func(core.PressEvent) { state.Refresh(false) },
				Style: core.Style{
					Width:          core.Pt(32),
					Height:         core.Pt(32),
					CornerRadius:   8,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					spinningIcon(cx, lucide.RefreshCw, 18, colors.Muted, state.syncing.Get),
				},
			},
		},
	}

	filterTab := func(f domain.Filter, label string, countFn func() int, testID string) core.Node {
		active := func() bool {
			return state.selectedCategoryID.Get() == 0 && state.filter.Get() == f
		}
		return base.Button{
			Label:  label,
			TestID: testID,
			OnPress: func(core.PressEvent) {
				cx.Batch(func() {
					state.selectedCategoryID.Set(0)
					state.filter.Set(f)
				})
				cx.PlayHaptic(core.HapticSelection)
			},
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            4,
				Height:         core.Pt(38),
				Padding:        core.Symmetric(0, 10),
			},
			StyleFunc: func() core.Style {
				return core.Style{Active: &core.Style{Background: colors.Hover()}}
			},
			Children: []core.Node{
				core.Text{
					Content:  label,
					MaxLines: 1,
					Style:    core.Style{FontSize: 13, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{Color: colors.Accent(), FontWeight: ui.Semibold}
						}
						return core.Style{Color: colors.Muted()}
					},
				},
				core.Show{
					When: func() bool { return countFn != nil && countFn() > 0 },
					Then: func(*core.Scope) core.Node {
						return core.Text{
							ContentFunc: func() string { return fmt.Sprintf("%d", countFn()) },
							MaxLines:    1,
							Style:       core.Style{FontSize: 11, FontWeight: ui.Medium},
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
						Right:        core.Pt(8),
						Bottom:       core.Pt(0),
						Left:         core.Pt(8),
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

	sectionHeaderForIndex := func(idx int) (string, int, bool, bool) {
		tasks := state.filteredTasks.Get()
		if idx < 0 || idx >= len(tasks) {
			return "", 0, false, false
		}
		f := state.filter.Get()
		cid := state.selectedCategoryID.Get()
		if cid == 0 && (f == domain.FilterCompleted || f == domain.FilterCancelled || f == domain.FilterSkipped) {
			if idx == 0 {
				return domain.FilterLabel(f), len(tasks), false, true
			}
			return "", 0, false, false
		}

		now := state.now()
		loc := state.location()
		curOverdue := domain.IsOverdue(tasks[idx], now, loc)
		defaultTitle := "待办清单"
		if cid == 0 && f == domain.FilterToday {
			defaultTitle = "今日待办"
		}

		countOverdue := func() int {
			n := 0
			for _, t := range tasks {
				if domain.IsOverdue(t, now, loc) {
					n++
				} else {
					break
				}
			}
			return n
		}

		if idx == 0 {
			if curOverdue {
				return "已过期", countOverdue(), true, true
			}
			return defaultTitle, len(tasks), false, true
		}

		prevOverdue := domain.IsOverdue(tasks[idx-1], now, loc)
		if prevOverdue && !curOverdue {
			return defaultTitle, len(tasks) - idx, false, true
		}
		return "", 0, false, false
	}

	hideBottomHairlineForIndex := func(idx int) bool {
		tasks := state.filteredTasks.Get()
		if idx < 0 || idx >= len(tasks)-1 {
			return true
		}
		_, _, _, nextStartsSection := sectionHeaderForIndex(idx + 1)
		return nextStartsSection
	}

	return v5Page(cx, "tasks-page", nil, header,
		core.View{
			Style: ui.FillRest,
			Children: []core.Node{
				// Collapsible Search Bar
				core.Show{
					When: state.searchOpen.Get,
					Then: func(*core.Scope) core.Node {
						return core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        8,
								Padding:    core.Edges{Top: 8, Right: 16, Bottom: 8, Left: 16},
								Borders:    core.Edges{Bottom: 1},
							},
							StyleFunc: func() core.Style {
								return core.Style{
									Background:   colors.Background(),
									BorderColors: core.EdgeColors{Bottom: colors.Line()},
								}
							},
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)},
									Children: []core.Node{
										ui.Input{
											Value:       state.searchQuery.Get,
											OnChange:    state.searchQuery.Set,
											Placeholder: "搜索标题、描述或分类...",
											Label:       "搜索任务",
											TestID:      "tasks-search-input",
											AutoFocus:   true,
											Style: core.Style{
												Height:       core.Pt(38),
												FontSize:     14,
												CornerRadius: 8,
											},
										},
									},
								},
								core.Show{
									When: func() bool { return state.searchQuery.Get() != "" },
									Then: func(*core.Scope) core.Node {
										return ui.IconButton{
											Icon:    lucide.X,
											Label:   "清除搜索",
											TestID:  "tasks-search-clear",
											Size:    34,
											OnPress: func() { state.searchQuery.Set("") },
										}
									},
								},
							},
						}
					},
				},

				// V5 Full-Bleed Underline Filter Tabs Strip
				core.View{
					TestID: "tasks-filter-tabs",
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Height:         core.Pt(38),
						Padding:        core.Symmetric(0, 10),
						Borders:        core.Edges{Bottom: 1},
					},
					StyleFunc: func() core.Style {
						return core.Style{
							Background:   colors.Background(),
							BorderColors: core.EdgeColors{Bottom: colors.Line()},
						}
					},
					Children: []core.Node{
						core.Show{
							When: func() bool { return state.selectedCategoryID.Get() == 0 },
							Then: func(*core.Scope) core.Node {
								return core.View{
									Style: core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										FlexGrow:       1,
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
											Children: []core.Node{
												filterTab(domain.FilterToday, "今天", func() int { return state.counts.Get().Today }, "tasks-tab-today"),
												filterTab(domain.FilterInbox, "收件箱", func() int { return state.counts.Get().Inbox }, "tasks-tab-inbox"),
												filterTab(domain.FilterUpcoming, "最近7天", func() int { return state.counts.Get().Upcoming }, "tasks-tab-upcoming"),
												filterTab(domain.FilterAll, "全部", func() int { return state.counts.Get().All }, "tasks-tab-all"),
											},
										},
										core.Show{
											When: func() bool {
												f := state.filter.Get()
												return f == domain.FilterCompleted || f == domain.FilterCancelled || f == domain.FilterSkipped
											},
											Then: func(*core.Scope) core.Node {
												return base.Button{
													Label:  "返回今天",
													TestID: "tasks-tab-back-today",
													OnPress: func(core.PressEvent) {
														state.filter.Set(domain.FilterToday)
														cx.PlayHaptic(core.HapticSelection)
													},
													Style: core.Style{
														Padding:      core.Symmetric(3, 8),
														CornerRadius: 6,
													},
													StyleFunc: func() core.Style { return core.Style{Background: accentSoftColor(cx)} },
													Children: []core.Node{
														core.Text{
															ContentFunc: func() string { return domain.FilterLabel(state.filter.Get()) + " ×" },
															Style:       core.Style{FontSize: 11.5, FontWeight: ui.Medium},
															StyleFunc:   ui.Colored(colors.Accent),
														},
													},
												}
											},
										},
									},
								}
							},
							Else: func(*core.Scope) core.Node {
								return core.View{
									Style: core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										FlexGrow:       1,
										Padding:        core.Symmetric(0, 6),
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
											Children: []core.Node{
												core.View{
													Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4},
													StyleFunc: func() core.Style {
														cid := state.selectedCategoryID.Get()
														for _, c := range state.viewCache.Get().Categories {
															if c.ID == cid {
																return core.Style{Background: softenCategoryColor(cx, c.Color)}
															}
														}
														return core.Style{Background: colors.Accent()}
													},
												},
												core.Text{
													ContentFunc: func() string {
														return fmt.Sprintf("%s · %d 项", headerTitle(), len(state.filteredTasks.Get()))
													},
													Style:     core.Style{FontSize: 12.5, FontWeight: ui.Medium},
													StyleFunc: ui.Colored(colors.Text),
												},
											},
										},
										base.Button{
											Label:  "返回今天",
											TestID: "tasks-clear-category",
											OnPress: func(core.PressEvent) {
												cx.Batch(func() {
													state.selectedCategoryID.Set(0)
													state.filter.Set(domain.FilterToday)
												})
												cx.PlayHaptic(core.HapticSelection)
											},
											Style: core.Style{
												Padding:      core.Symmetric(3, 9),
												CornerRadius: 6,
											},
											StyleFunc: func() core.Style { return core.Style{Background: accentSoftColor(cx)} },
											Children: []core.Node{
												core.Text{
													Content:   "查看今天",
													Style:     core.Style{FontSize: 11.5, FontWeight: ui.Medium},
													StyleFunc: ui.Colored(colors.Accent),
												},
											},
										},
									},
								}
							},
						},
					},
				},

				// Full-Bleed Offline / Conflict Status Banner (only shown when needed)
				core.Show{
					When: func() bool {
						return state.offline.Get() || state.ConflictCount() > 0 || state.syncError.Get() != ""
					},
					Then: func(*core.Scope) core.Node {
						return base.Button{
							Label:  "查看同步状态",
							TestID: "tasks-sync-banner",
							OnPress: func(core.PressEvent) {
								state.OpenSyncCenter()
							},
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        8,
								Padding:    core.Symmetric(8, 16),
								Borders:    core.Edges{Bottom: 1},
							},
							StyleFunc: func() core.Style {
								if state.ConflictCount() > 0 {
									return core.Style{
										Background:   ui.TintsOf(cx).Danger(),
										BorderColors: core.EdgeColors{Bottom: ui.Alpha(colors.Danger(), 0.22)},
									}
								}
								return core.Style{
									Background:   ui.TintsOf(cx).Warn(),
									BorderColors: core.EdgeColors{Bottom: ui.Alpha(colors.Warn(), 0.22)},
								}
							},
							Children: []core.Node{
								ui.Icon(lucide.CloudOff, 14, func() core.Color {
									if state.ConflictCount() > 0 {
										return colors.Danger()
									}
									return colors.Warn()
								}),
								core.Text{
									ContentFunc: func() string {
										if c := state.ConflictCount(); c > 0 {
											return fmt.Sprintf("有 %d 项同步冲突或异常，点击前往处理", c)
										}
										if state.offline.Get() {
											if p := state.PendingCount(); p > 0 {
												return fmt.Sprintf("当前离线 · %d 项本地修改待同步", p)
											}
											return "当前离线，正在浏览本地缓存"
										}
										return state.syncError.Get()
									},
									MaxLines: 2,
									Style:    core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: 1},
									StyleFunc: func() core.Style {
										if state.ConflictCount() > 0 {
											return core.Style{Color: colors.Danger()}
										}
										return core.Style{Color: colors.Warn()}
									},
								},
								ui.Icon(lucide.ChevronRight, 14, colors.Faint),
							},
						}
					},
				},

				// Smooth fling + virtualization + pull-to-refresh via smoothRefreshScroll.
				smoothRefreshScroll(cx, smoothRefreshScrollOptions{
					RefreshTestID: "tasks-refresh",
					ScrollTestID:  "tasks-scroll",
					OnRefresh:     func() { state.Refresh(true) },
					Refreshing:    state.refreshing.Get,
					Children: []core.Node{
						core.List{
							Viewport:      core.ListViewportParent,
							EstimatedSize: 58,
							Gap:           0,
							Count:         func() int { return len(state.filteredTasks.Get()) },
							Key: func(i int) any {
								tasks := state.filteredTasks.Get()
								if i >= 0 && i < len(tasks) {
									if tasks[i].InstanceID != "" {
										return fmt.Sprintf("%d:%s", tasks[i].ID, tasks[i].InstanceID)
									}
									return tasks[i].ID
								}
								return i
							},
							Empty: emptyTasksCard(cx, state, openQuickAdd),
							Style: core.Style{
								Padding: core.Edges{Top: 0, Right: 0, Bottom: 12, Left: 0},
							},
							Row: func(cx *core.Scope, row core.ListRow) core.Node {
								item := func() api.Task {
									tasks := state.filteredTasks.Get()
									idx := row.Index()
									if idx >= 0 && idx < len(tasks) {
										return tasks[idx]
									}
									return api.Task{}
								}
								secInfo := func() (string, int, bool, bool) {
									return sectionHeaderForIndex(row.Index())
								}
								hideLine := func() bool {
									return hideBottomHairlineForIndex(row.Index())
								}
								return swipeableTaskRow(cx, state, nav, item, secInfo, hideLine)
							},
						},
						// Collapsible "已完成" section at bottom of Today view
						core.Show{
							When: func() bool { return len(todayCompletedTasks()) > 0 },
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{Padding: core.Edges{Bottom: 88}},
									Children: []core.Node{
										base.Button{
											Label: "展开或收起今日已完成任务",
											OnPress: func(core.PressEvent) {
												todayCompletedOpen.Set(!todayCompletedOpen.GetUntracked())
												cx.PlayHaptic(core.HapticSelection)
											},
											Style: core.Style{
												Direction:      core.Row,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifySpaceBetween,
												MinHeight:      core.Pt(30),
												Padding:        core.Symmetric(5, 16),
												Borders:        core.Edges{Top: 1, Bottom: 1},
											},
											StyleFunc: func() core.Style {
												return core.Style{
													Background:   colors.Inset(),
													BorderColors: core.EdgeColors{Top: colors.Line(), Bottom: colors.Line()},
												}
											},
											Children: []core.Node{
												core.View{
													Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
													Children: []core.Node{
														ui.Icon(lucide.CircleCheck, 13, colors.Up),
														core.Text{
															ContentFunc: func() string {
																return fmt.Sprintf("已完成 · %d", len(todayCompletedTasks()))
															},
															Style:     core.Style{FontSize: 12, FontWeight: ui.Semibold},
															StyleFunc: ui.Colored(colors.Muted),
														},
													},
												},
												ui.Icon(func() *core.SVG {
													if todayCompletedOpen.Get() {
														return lucide.ChevronUp()
													}
													return lucide.ChevronDown()
												}, 14, colors.Faint),
											},
										},
										core.Show{
											When: todayCompletedOpen.Get,
											Then: func(cx *core.Scope) core.Node {
												return core.Dynamic(func(cx *core.Scope) core.Node {
													done := todayCompletedTasks()
													rows := make([]core.Node, 0, len(done))
													for i := range done {
														t := done[i]
														isLast := i == len(done)-1
														rows = append(rows, swipeableTaskRow(
															cx,
															state,
															nav,
															func() api.Task { return t },
															func() (string, int, bool, bool) { return "", 0, false, false },
															func() bool { return isLast },
														))
													}
													return core.View{Children: rows}
												})
											},
										},
									},
								}
							},
							Else: func(*core.Scope) core.Node {
								return core.View{Style: core.Style{Height: core.Pt(80)}}
							},
						},
					},
				}),

				// Sleek 50pt Tech Blue R16 FAB:
				//   - Short tap (<260ms): opens Quick-Add Sheet
				//   - Hold (>=260ms): WeChat-style hold-to-talk voice task creation
				//     (slide up >64pt to cancel, release to transcribe & AI-parse)
				func() core.Node {
					var (
						holdTimer        *time.Timer
						holdStartedVoice bool
						touchDown        bool
						lastTouchUp      time.Time
					)
					cancelHoldTimer := func() {
						if holdTimer != nil {
							holdTimer.Stop()
							holdTimer = nil
						}
					}
					cx.Cleanup(cancelHoldTimer)

					animateFAB := func(scale float64) {
						if cx.Env().ReduceMotion() {
							fabScale.Set(scale)
							return
						}
						cx.StartAnimation(core.Spring(fabScale, scale, core.SpringConfig{Stiffness: 420, Damping: 22}), nil)
					}

					return core.View{
						TestID: "tasks-fab-add",
						Label:  "新建任务，长按语音创建",
						OnPress: func(core.PressEvent) {
							// Ignore click if touch responder just handled this gesture.
							if touchDown || time.Since(lastTouchUp) < 250*time.Millisecond {
								return
							}
							openQuickAdd()
						},
						Responder: &core.Responder{
							Claims: []core.TouchClaim{{}},
							Keep:   true,
							BlockNative: func(core.ResponderEvent) bool {
								return true
							},
							OnGrant: func(core.ResponderEvent) {
								touchDown = true
								holdStartedVoice = false
								cancelHoldTimer()
								animateFAB(0.90)
								holdTimer = time.AfterFunc(260*time.Millisecond, func() {
									cx.Post(func() {
										if !touchDown || holdStartedVoice {
											return
										}
										holdStartedVoice = true
										animateFAB(1.14)
										vc.beginHoldRecording()
									})
								})
							},
							OnMove: func(e core.ResponderEvent) {
								if !touchDown {
									return
								}
								if holdStartedVoice {
									vc.setCancelZone(e.Gesture.Delta.Y < -64)
									return
								}
								if math.Abs(float64(e.Gesture.Delta.X)) > 26 || math.Abs(float64(e.Gesture.Delta.Y)) > 26 {
									cancelHoldTimer()
								}
							},
							OnRelease: func(e core.ResponderEvent) {
								if !touchDown {
									return
								}
								touchDown = false
								lastTouchUp = time.Now()
								cancelHoldTimer()
								animateFAB(1.0)
								if holdStartedVoice {
									holdStartedVoice = false
									vc.finishHoldRecording()
									return
								}
								if math.Abs(float64(e.Gesture.Delta.X)) <= 24 && math.Abs(float64(e.Gesture.Delta.Y)) <= 24 {
									openQuickAdd()
								}
							},
							OnTerminate: func(core.ResponderEvent) {
								touchDown = false
								lastTouchUp = time.Now()
								cancelHoldTimer()
								animateFAB(1.0)
								if holdStartedVoice {
									holdStartedVoice = false
									vc.cancelRecording("")
								}
							},
						},
						Style: core.Style{
							Position:       core.Absolute,
							Right:          core.Pt(16),
							Bottom:         core.Pt(16),
							Width:          core.Pt(50),
							Height:         core.Pt(50),
							CornerRadius:   16,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Animated:       &core.AnimatedStyle{Scale: fabScale},
						},
						StyleFunc: func() core.Style {
							bg := colors.AccentFill()
							if vc.stage.Get() == voiceRecording && vc.cancelZone.Get() {
								bg = colors.Danger()
							}
							return core.Style{
								Background: bg,
								Shadows: []core.BoxShadow{
									ui.Shadow(0, 4, 14, -2, ui.Alpha(bg, 0.36)),
									ui.Shadow(0, 2, 4, 0, core.RGBA(0x1C1917, 0.12)),
								},
							}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return vc.stage.Get() == voiceRecording },
								Then: func(*core.Scope) core.Node {
									return ui.Icon(lucide.Mic, 22, colors.OnAccent)
								},
								Else: func(*core.Scope) core.Node {
									return core.View{
										Style: core.Style{Animated: &core.AnimatedStyle{Rotate: fabRotate}},
										Children: []core.Node{
											ui.Icon(lucide.Plus, 22, colors.OnAccent),
										},
									}
								},
							},
						},
					}
				}(),

				// Mobile Quick-Add Bottom Sheet
				quickAddSheet(cx, state, nav, quickOpen, quickTitle, quickDatePreset, quickPriority, quickCatIDs, submitQuickAdd, resolvePresetDue),

				// WeChat-style Hold-to-Talk Recording / Processing HUD & Task Preview Sheet
				voiceOverlayView(cx, vc, func(text string) {
					quickTitle.Set(text)
					quickOpen.Set(true)
				}),
				voicePreviewSheet(cx, vc),
			},
		},
	)
}

// rowCompleteExit is how long a completed row fades before it leaves the list
// (the macOS and web clients use the same 120ms).
const rowCompleteExit = 120 * time.Millisecond

// swipeableTaskRow is a recycled, ultra-lightweight V5 full-bleed virtualized list cell with:
//   - Optional inline slim #F8FAFC section strip when a section starts
//   - Zero multi-layer blurred shadows & zero idle Canvas views for buttery 120Hz scrolling
//   - Flush edge-to-edge swipe gestures (right = complete/restore, left = postpone to tomorrow)
//   - Crisp completion: check + haptic, row fades and leaves after rowCompleteExit
func swipeableTaskRow(
	cx *core.Scope,
	state *AppState,
	nav *base.Nav[taskRoute],
	item func() api.Task,
	sectionInfo func() (title string, count int, isOverdue bool, show bool),
	hideBottomHairline func() bool,
) core.Node {
	colors := ui.ColorsOf(cx)
	completed := func() bool { return item().Status == "completed" }

	tx := core.NewAnimatedValue(cx, 0)
	checkScale := core.NewAnimatedValue(cx, 1)
	checkingTaskID := core.NewSignal(cx, int64(0))
	fadingTaskID := core.NewSignal(cx, int64(0))
	swipingDir := core.NewSignal(cx, 0) // -1 left (tomorrow/delete), 0 idle, +1 right (complete)
	leftActionsOpen := core.NewSignal(cx, false)

	const swipeThreshold = 68.0
	const leftRevealWidth = 136.0
	const maxSwipeRight = 112.0
	const maxSwipeLeft = 160.0

	isCheckedVisual := func() bool {
		t := item()
		return t.Status == "completed" || (checkingTaskID.Get() != 0 && checkingTaskID.Get() == t.ID)
	}

	triggerToggleWithDelight := func() {
		t := item()
		if t.ID == 0 {
			return
		}
		if t.ReadOnly {
			state.ToggleTaskStatus(t)
			return
		}
		if t.Status == "completed" || cx.Env().ReduceMotion() {
			springPop(cx, checkScale, 0.82)
			state.ToggleTaskStatus(t)
			return
		}
		if checkingTaskID.GetUntracked() == t.ID {
			return
		}
		// Crisp like the macOS client: the check lands and the row starts
		// fading on the same tap, and the task completes (leaving the list)
		// after rowCompleteExit, with no lingering celebration.
		checkingTaskID.Set(t.ID)
		fadingTaskID.Set(t.ID)
		cx.PlayHaptic(core.HapticSuccess)
		springPop(cx, checkScale, 0.82)
		cx.AfterFunc(rowCompleteExit, func() {
			checkingTaskID.Set(0)
			fadingTaskID.Set(0)
			state.ToggleTaskStatus(t)
		})
	}

	snapBack := func() {
		swipingDir.Set(0)
		leftActionsOpen.Set(false)
		if cx.Env().ReduceMotion() {
			tx.Set(0)
			return
		}
		cx.StartAnimation(core.Spring(tx, 0, core.SpringConfig{Stiffness: 360, Damping: 26}), nil)
	}

	snapLeftOpen := func() {
		swipingDir.Set(-1)
		leftActionsOpen.Set(true)
		if cx.Env().ReduceMotion() {
			tx.Set(-leftRevealWidth)
			return
		}
		cx.StartAnimation(core.Spring(tx, -leftRevealWidth, core.SpringConfig{Stiffness: 360, Damping: 26}), nil)
	}

	onPan := func(e core.PanEvent) {
		t := item()
		if t.ID == 0 || t.ReadOnly {
			return
		}
		baseOffset := 0.0
		if leftActionsOpen.GetUntracked() {
			baseOffset = -leftRevealWidth
		}
		dx := baseOffset + float64(e.Translation.X)
		clamped := math.Max(-maxSwipeLeft, math.Min(maxSwipeRight, dx))
		switch e.Phase {
		case core.GestureBegan, core.GestureChanged:
			tx.Set(clamped)
			if clamped > 14 {
				swipingDir.Set(1)
			} else if clamped < -14 {
				swipingDir.Set(-1)
			} else {
				swipingDir.Set(0)
			}
		case core.GestureEnded:
			if clamped >= swipeThreshold {
				snapBack()
				triggerToggleWithDelight()
			} else if clamped <= -swipeThreshold {
				snapLeftOpen()
			} else {
				snapBack()
			}
		case core.GestureCancelled:
			if leftActionsOpen.GetUntracked() {
				snapLeftOpen()
			} else {
				snapBack()
			}
		}
	}

	return core.View{
		Children: []core.Node{
			// Optional Full-Bleed #F8FAFC Section Strip
			core.Show{
				When: func() bool {
					_, _, _, show := sectionInfo()
					return show
				},
				Then: func(*core.Scope) core.Node {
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
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									title, _, _, _ := sectionInfo()
									return title
								},
								Style: core.Style{FontSize: 11.5, FontWeight: ui.Semibold},
								StyleFunc: func() core.Style {
									_, _, overdue, _ := sectionInfo()
									if overdue {
										return core.Style{Color: colors.Danger()}
									}
									return core.Style{Color: colors.Muted()}
								},
							},
							core.Text{
								ContentFunc: func() string {
									_, count, _, _ := sectionInfo()
									return fmt.Sprintf("%d 项", count)
								},
								Style:     core.Style{FontSize: 11, FontWeight: ui.Medium},
								StyleFunc: ui.Colored(colors.Faint),
							},
						},
					}
				},
			},

			// Flush Edge-to-Edge Swipeable Row
			core.View{
				StyleFunc: func() core.Style {
					if swipingDir.Get() != 0 {
						return core.Style{Overflow: core.Hidden}
					}
					return core.Style{}
				},
				Children: []core.Node{
					// Swipe Reveal Backdrop (mounted while dragging or left-actions are open)
					core.Show{
						When: func() bool { return swipingDir.Get() != 0 || leftActionsOpen.Get() },
						Then: func(*core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Position:       core.Absolute,
									Top:            core.Pt(0),
									Right:          core.Pt(0),
									Bottom:         core.Pt(0),
									Left:           core.Pt(0),
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
								},
								Children: []core.Node{
									// Right-swipe completion green reveal
									core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Gap:        6,
											FlexGrow:   1,
											Height:     core.Pct(100),
											Padding:    core.Symmetric(0, 18),
										},
										StyleFunc: func() core.Style {
											if swipingDir.Get() > 0 {
												return core.Style{Background: colors.Up()}
											}
											return core.Style{Display: core.DisplayNone}
										},
										Children: []core.Node{
											ui.Icon(lucide.Check, 16, ui.Fixed(core.RGB(0xFFFFFF))),
											core.Text{
												ContentFunc: func() string {
													if completed() {
														return "恢复待办"
													}
													return "完成"
												},
												Style: core.Style{FontSize: 13, FontWeight: ui.Semibold, Color: core.RGB(0xFFFFFF)},
											},
										},
									},
									// Left-swipe dual action tiles: 明天 (#F59E0B) + 删除 (#EF4444)
									core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignStretch,
											Height:     core.Pct(100),
											Margin:     core.Edges{Left: 0},
										},
										StyleFunc: func() core.Style {
											if swipingDir.Get() < 0 || leftActionsOpen.Get() {
												return core.Style{FlexGrow: 1, JustifyContent: core.JustifyEnd}
											}
											return core.Style{Display: core.DisplayNone}
										},
										Children: []core.Node{
											base.Button{
												Label: "推迟明天",
												OnPress: func(core.PressEvent) {
													t := item()
													snapBack()
													if t.ID != 0 {
														state.RescheduleTaskTomorrow(t)
													}
												},
												Style: core.Style{
													Width:          core.Pt(68),
													Height:         core.Pct(100),
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
													Gap:            3,
												},
												StyleFunc: ui.Filled(colors.Warn),
												Children: []core.Node{
													ui.Icon(lucide.Clock, 15, ui.Fixed(core.RGB(0xFFFFFF))),
													core.Text{
														Content: "明天",
														Style:   core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Color: core.RGB(0xFFFFFF)},
													},
												},
											},
											base.Button{
												Label: "删除任务",
												OnPress: func(core.PressEvent) {
													t := item()
													snapBack()
													if t.ID != 0 {
														_ = state.DeleteTask(t)
													}
												},
												Style: core.Style{
													Width:          core.Pt(68),
													Height:         core.Pct(100),
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
													Gap:            3,
												},
												StyleFunc: ui.Filled(colors.Danger),
												Children: []core.Node{
													ui.Icon(lucide.Trash, 15, ui.Fixed(core.RGB(0xFFFFFF))),
													core.Text{
														Content: "删除",
														Style:   core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Color: core.RGB(0xFFFFFF)},
													},
												},
											},
										},
									},
								},
							}
						},
					},

					// Foreground Full-Bleed High-Density Task Row (zero outer borders, inset hairline)
					core.View{
						OnPan: onPan,
						PanActivation: core.PanActivation{
							ActiveOffsetX: 6,
							FailOffsetY:   7,
						},
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignStart,
							MinHeight:  core.Pt(48),
							Padding:    core.Edges{Top: 9, Right: 16, Bottom: 9, Left: 10},
							Gap:        4,
							Animated: &core.AnimatedStyle{
								TranslateX: tx,
							},
						},
						StyleFunc: func() core.Style {
							bg := colors.Background()
							t := item()
							if t.ID != 0 && state.recentTaskID.Get() == t.ID {
								bg = accentSoftColor(cx)
							}
							s := core.Style{Background: bg}
							if t.ID != 0 && fadingTaskID.Get() == t.ID {
								s.Opacity = core.Alpha(0.35)
							}
							return s
						},
						Children: []core.Node{
							// Flush-left 3pt Overdue Indicator Bar
							core.Show{
								When: func() bool {
									t := item()
									return t.ID != 0 && domain.IsOverdue(t, state.now(), state.location())
								},
								Then: func(*core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											Position: core.Absolute,
											Top:      core.Pt(0),
											Bottom:   core.Pt(0),
											Left:     core.Pt(0),
											Width:    core.Pt(3),
										},
										StyleFunc: ui.Filled(colors.Danger),
									}
								},
							},

							// Circular Check Button + On-Demand Celebration Sparkle Canvas
							core.View{
								Style: core.Style{
									Width:          core.Pt(34),
									Height:         core.Pt(34),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     0,
								},
								Children: []core.Node{
									base.Button{
										LabelFunc: func() string { return "切换完成 " + item().Title },
										OnPress: func(core.PressEvent) {
											triggerToggleWithDelight()
										},
										Style: core.Style{
											Width:          core.Pt(34),
											Height:         core.Pt(34),
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											CornerRadius:   17,
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{
													Width:          core.Pt(20),
													Height:         core.Pt(20),
													CornerRadius:   10,
													BorderWidth:    1.75,
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
													Animated:       &core.AnimatedStyle{Scale: checkScale},
												},
												StyleFunc: func() core.Style {
													t := item()
													if isCheckedVisual() {
														return core.Style{
															Background:  colors.Up(),
															BorderColor: colors.Up(),
														}
													}
													rim := colors.Track()
													if t.Priority > 0 {
														rim = priorityColor(cx, t.Priority)
													}
													return core.Style{
														Background:  core.Transparent,
														BorderColor: rim,
													}
												},
												Children: []core.Node{
													core.Show{
														When: isCheckedVisual,
														Then: func(*core.Scope) core.Node {
															return ui.Icon(lucide.Check, 12, colors.OnAccent)
														},
													},
												},
											},
										},
									},
								},
							},

							// Tappable Task Body -> Push Detail Screen (or snap back if swipe actions open)
							base.Button{
								LabelFunc: func() string { return item().Title },
								OnPress: func(core.PressEvent) {
									if leftActionsOpen.GetUntracked() {
										snapBack()
										return
									}
									if t := item(); t.ID != 0 {
										nav.Push(taskRoute{kind: routeTaskDetail, taskID: t.ID})
									}
								},
								Style: core.Style{
									FlexGrow:   1,
									FlexShrink: 1,
									MinWidth:   core.Pt(0),
									Padding:    core.Edges{Top: 3, Right: 2, Bottom: 1, Left: 0},
									Gap:        4,
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return item().Title },
										// One line: long titles truncate; the detail shows them in full.
										MaxLines: 1,
										Style: core.Style{
											FontSize:   14.5,
											LineHeight: 20,
											FontWeight: ui.Medium,
										},
										StyleFunc: func() core.Style {
											if isCheckedVisual() {
												return core.Style{
													Color:          colors.Faint(),
													TextDecoration: core.TextDecorationLineThrough,
												}
											}
											return core.Style{Color: colors.Text()}
										},
									},

									// Zero-allocation recycled metadata slots
									core.View{
										Style: core.Style{
											Direction:  core.Row,
											Wrap:       core.Wrap,
											AlignItems: core.AlignCenter,
											Gap:        8,
										},
										StyleFunc: func() core.Style {
											t := item()
											if t.ID == 0 {
												return core.Style{Display: core.DisplayNone}
											}
											dateLabel, _ := domain.FormatTaskDate(t, state.now(), state.location())
											hasMeta := dateLabel != "" || len(t.Categories) > 0 || t.Recurring() || strings.TrimSpace(t.Description) != "" || state.TaskHasPending(t.ID)
											if !hasMeta {
												return core.Style{Display: core.DisplayNone}
											}
											return core.Style{}
										},
										Children: []core.Node{
											// Slot 1: Date
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3},
												StyleFunc: func() core.Style {
													dateLabel, _ := domain.FormatTaskDate(item(), state.now(), state.location())
													if dateLabel == "" {
														return core.Style{Display: core.DisplayNone}
													}
													return core.Style{}
												},
												Children: []core.Node{
													ui.Icon(lucide.Calendar, 11, func() core.Color {
														t := item()
														label, overdue := domain.FormatTaskDate(t, state.now(), state.location())
														if overdue {
															return colors.Danger()
														}
														if strings.HasPrefix(label, "今天 ") {
															return colors.Accent()
														}
														return colors.Muted()
													}),
													core.Text{
														ContentFunc: func() string {
															label, _ := domain.FormatTaskDate(item(), state.now(), state.location())
															return label
														},
														MaxLines: 1,
														Style:    core.Style{FontSize: 11.5, FontWeight: ui.Medium},
														StyleFunc: func() core.Style {
															label, overdue := domain.FormatTaskDate(item(), state.now(), state.location())
															if overdue {
																return core.Style{Color: colors.Danger()}
															}
															if strings.HasPrefix(label, "今天 ") {
																return core.Style{Color: colors.Accent()}
															}
															return core.Style{Color: colors.Muted()}
														},
													},
												},
											},

											// Slot 2: Soft R4 Priority Badge (matching V5 Pixso)
											core.View{
												Style: core.Style{
													Direction:    core.Row,
													AlignItems:   core.AlignCenter,
													Padding:      core.Symmetric(1, 5),
													CornerRadius: 4,
												},
												// Priority reads from the checkbox ring (as on macOS and
												// web); no extra "高" badge in the row.
												StyleFunc: func() core.Style {
													return core.Style{Display: core.DisplayNone}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string { return domain.PriorityLabel(item().Priority) },
														MaxLines:    1,
														Style:       core.Style{FontSize: 10.5, FontWeight: ui.Semibold},
														StyleFunc: func() core.Style {
															return core.Style{Color: priorityColor(cx, item().Priority)}
														},
													},
												},
											},

											// Slot 3: Primary Category Dot + Text
											core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        4,
												},
												StyleFunc: func() core.Style {
													if len(item().Categories) == 0 {
														return core.Style{Display: core.DisplayNone}
													}
													return core.Style{}
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
														StyleFunc: func() core.Style {
															cats := item().Categories
															if len(cats) == 0 {
																return core.Style{Background: colors.Faint()}
															}
															return core.Style{Background: softenCategoryColor(cx, cats[0].Color)}
														},
													},
													core.Text{
														ContentFunc: func() string {
															cats := item().Categories
															if len(cats) == 0 {
																return ""
															}
															label := cats[0].Name
															if len(cats) > 1 {
																label += fmt.Sprintf(" +%d", len(cats)-1)
															}
															return label
														},
														MaxLines:  1,
														Style:     core.Style{FontSize: 11.5},
														StyleFunc: ui.Colored(colors.Muted),
													},
												},
											},

											// Slot 4: Compact Aux Flags (Recurring / Notes / Pending)
											core.Text{
												ContentFunc: func() string {
													t := item()
													var parts []string
													if t.Recurring() {
														parts = append(parts, "↻ 重复")
													}
													if strings.TrimSpace(t.Description) != "" {
														parts = append(parts, "✎ 备注")
													}
													if state.TaskHasPending(t.ID) {
														parts = append(parts, "待同步")
													}
													return strings.Join(parts, " · ")
												},
												MaxLines: 1,
												Style:    core.Style{FontSize: 11.5},
												StyleFunc: func() core.Style {
													t := item()
													if !t.Recurring() && strings.TrimSpace(t.Description) == "" && !state.TaskHasPending(t.ID) {
														return core.Style{Display: core.DisplayNone}
													}
													if state.TaskHasPending(t.ID) {
														return core.Style{Color: colors.Warn()}
													}
													return core.Style{Color: colors.Faint()}
												},
											},
										},
									},
								},
							},
						},
					},

					// Bottom #F1F5F9 Inset Hairline aligned with task title text (Left: 48pt)
					core.View{
						Style: core.Style{
							Position: core.Absolute,
							Right:    core.Pt(0),
							Bottom:   core.Pt(0),
							Left:     core.Pt(48),
							Height:   core.Pt(1),
						},
						StyleFunc: func() core.Style {
							if hideBottomHairline() {
								return core.Style{Display: core.DisplayNone}
							}
							return core.Style{Background: colors.Line()}
						},
					},
				},
			},
		},
	}
}

func emptyTasksCard(cx *core.Scope, state *AppState, onAdd func()) core.Node {
	colors := ui.ColorsOf(cx)
	isTodayClear := func() bool {
		return state.searchQuery.Get() == "" && state.selectedCategoryID.Get() == 0 && state.filter.Get() == domain.FilterToday
	}
	return core.View{
		TestID: "tasks-empty",
		Style: core.Style{
			Padding:        core.Symmetric(56, 24),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            10,
		},
		Children: []core.Node{
			core.Show{
				When: isTodayClear,
				Then: func(cx *core.Scope) core.Node {
					return warmSunCelebration(cx)
				},
				Else: func(*core.Scope) core.Node {
					return ui.Icon(lucide.Inbox, 34, colors.Faint)
				},
			},
			core.Text{
				ContentFunc: func() string {
					if state.searchQuery.Get() != "" {
						return "没有匹配的任务"
					}
					if isTodayClear() {
						return "今日待办已全部清零"
					}
					return "这里还没有任务"
				},
				Style:     core.Style{FontSize: 15.5, FontWeight: ui.Semibold},
				StyleFunc: ui.Colored(colors.Text),
			},
			core.Text{
				ContentFunc: func() string {
					if state.searchQuery.Get() != "" {
						return "试试其他关键词，或清空搜索条件"
					}
					if isTodayClear() {
						return "享受片刻从容，或点击右下角 + 记录新灵感"
					}
					return "点击右下角 + 快速记录一条新待办"
				},
				Style:     core.Style{FontSize: 13, LineHeight: 19, TextAlign: core.TextAlignCenter},
				StyleFunc: ui.Colored(colors.Muted),
			},
			core.Show{
				When: func() bool { return state.searchQuery.Get() == "" },
				Then: func(*core.Scope) core.Node {
					return ui.Button{
						Text:    "新建任务",
						Icon:    lucide.Plus,
						Variant: ui.ButtonPrimary,
						OnPress: onAdd,
						Style:   core.Style{Margin: core.Edges{Top: 6}, Height: core.Pt(40), CornerRadius: 10},
					}
				},
			},
		},
	}
}

func quickAddSheet(
	cx *core.Scope,
	state *AppState,
	nav *base.Nav[taskRoute],
	open *core.Signal[bool],
	title *core.Signal[string],
	datePreset *core.Signal[string],
	priority *core.Signal[int],
	catIDs *core.Signal[[]int64],
	onSubmit func(),
	resolveDue func(string) (*time.Time, bool),
) core.Node {
	colors := ui.ColorsOf(cx)

	dateChip := func(key, label string) core.Node {
		active := func() bool { return datePreset.Get() == key }
		return base.Button{
			Label:  label,
			TestID: "quick-date-" + key,
			OnPress: func(core.PressEvent) {
				datePreset.Set(key)
				cx.PlayHaptic(core.HapticSelection)
			},
			Style: core.Style{
				Height:         core.Pt(30),
				Padding:        core.Symmetric(0, 11),
				CornerRadius:   8,
				BorderWidth:    1,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.AccentFill(), BorderColor: colors.AccentFill()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 12.5, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{Color: colors.OnAccent()}
						}
						return core.Style{Color: colors.Text()}
					},
				},
			},
		}
	}

	prioChip := func(p int, label string) core.Node {
		active := func() bool { return priority.Get() == p }
		return base.Button{
			Label:  "优先级 " + label,
			TestID: fmt.Sprintf("quick-prio-%d", p),
			OnPress: func(core.PressEvent) {
				priority.Set(p)
				cx.PlayHaptic(core.HapticSelection)
			},
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				Gap:            5,
				Height:         core.Pt(30),
				Padding:        core.Symmetric(0, 11),
				CornerRadius:   8,
				BorderWidth:    1,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: accentSoftColor(cx), BorderColor: colors.Accent()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4},
					StyleFunc: func() core.Style {
						return core.Style{Background: priorityColor(cx, p)}
					},
				},
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 12.5, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{Color: colors.Accent()}
						}
						return core.Style{Color: colors.Text()}
					},
				},
			},
		}
	}

	return v5Sheet(cx, open.Get, func() { open.Set(false) },
		core.View{
			Style: core.Style{Gap: 10, Padding: core.Edges{Top: 2, Bottom: 2}},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					Children: []core.Node{
						core.Text{
							Content:   "快速添加任务",
							Style:     core.Style{FontSize: 15.5, FontWeight: ui.Semibold},
							StyleFunc: ui.Colored(colors.Text),
						},
						ui.Button{
							Text:    "完整编辑",
							Variant: ui.ButtonGhost,
							TestID:  "quick-expand-detail",
							OnPress: func() {
								due, _ := resolveDue(datePreset.GetUntracked())
								seed := taskDraftSeed{
									title:       title.GetUntracked(),
									priority:    priority.GetUntracked(),
									dueDate:     due,
									categoryIDs: slices.Clone(catIDs.GetUntracked()),
								}
								open.Set(false)
								nav.Push(taskRoute{kind: routeTaskCreate, draft: seed})
							},
						},
					},
				},

				ui.Input{
					Value:       title.Get,
					OnChange:    title.Set,
					Placeholder: "准备做点什么？",
					Label:       "任务标题",
					TestID:      "quick-title-input",
					AutoFocus:   true,
					OnSubmit:    func(string) { onSubmit() },
					Style: core.Style{
						Height:       core.Pt(42),
						FontSize:     15,
						CornerRadius: 8,
						Padding:      core.Symmetric(0, 12),
					},
				},

				// Date Presets
				core.View{
					Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
					Children: []core.Node{
						dateChip("none", "无日期"),
						dateChip("today", "今天"),
						dateChip("tomorrow", "明天"),
						dateChip("next_week", "下周"),
					},
				},

				// Priority Presets
				core.View{
					Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
					Children: []core.Node{
						prioChip(1, "高"),
						prioChip(0, "普通"),
						prioChip(-1, "低"),
					},
				},

				// Categories Picker
				core.Show{
					When: func() bool { return len(state.viewCache.Get().Categories) > 0 },
					Then: func(*core.Scope) core.Node {
						return core.View{
							Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
							Children: []core.Node{
								core.Each(
									func() []api.Category { return state.viewCache.Get().Categories },
									func(c api.Category) int64 { return c.ID },
									func(cx *core.Scope, cat func() api.Category, _ func() int) core.Node {
										selected := func() bool { return slices.Contains(catIDs.Get(), cat().ID) }
										return base.Button{
											Label: cat().Name,
											OnPress: func(core.PressEvent) {
												id := cat().ID
												cur := slices.Clone(catIDs.GetUntracked())
												if idx := slices.Index(cur, id); idx >= 0 {
													cur = slices.Delete(cur, idx, idx+1)
												} else {
													cur = append(cur, id)
												}
												catIDs.Set(cur)
												cx.PlayHaptic(core.HapticSelection)
											},
											Style: core.Style{
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          5,
												Height:       core.Pt(28),
												Padding:      core.Symmetric(0, 10),
												CornerRadius: 8,
												BorderWidth:  1,
											},
											StyleFunc: func() core.Style {
												if selected() {
													return core.Style{Background: accentSoftColor(cx), BorderColor: colors.Accent()}
												}
												return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
											},
											Children: []core.Node{
												core.Text{
													ContentFunc: func() string {
														c := cat()
														if c.Emoji != "" {
															return c.Emoji + " " + c.Name
														}
														return c.Name
													},
													Style: core.Style{FontSize: 12},
													StyleFunc: func() core.Style {
														if selected() {
															return core.Style{Color: colors.Accent()}
														}
														return core.Style{Color: colors.Text()}
													},
												},
											},
										}
									},
								),
							},
						}
					},
				},

				ui.Button{
					Text:    "添加任务",
					Variant: ui.ButtonPrimary,
					TestID:  "quick-submit-btn",
					OnPress: onSubmit,
					Style:   core.Style{Width: core.Pct(100), Height: core.Pt(42), CornerRadius: 10},
				},
			},
		},
	)
}
