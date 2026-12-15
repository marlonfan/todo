package app

import (
	"fmt"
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

type calRouteKind int

const (
	calRouteMain calRouteKind = iota
	calRouteTaskDetail
	calRouteTaskCreate
)

type calendarRoute struct {
	kind   calRouteKind
	taskID int64
	draft  taskDraftSeed
}

type calendarAgendaItem struct {
	id         string
	task       *api.Task
	title      string
	startText  string
	endText    string
	sortTime   time.Time
	allDay     bool
	priority   int
	completed  bool
	readOnly   bool
	source     string
	recurring  bool
	catColor   string
	catName    string
	isExternal bool
}

func calendarTab(cx *core.Scope, state *AppState) core.Node {
	nav := base.NewNav(cx, calendarRoute{kind: calRouteMain})

	cx.Effect(func() {
		inDetail := nav.Depth() > 0
		if state.activeTab.Get() == 1 {
			state.hideTabBar.Set(inDetail)
		}
	})

	return nav.Stack(ui.FillRest, func(cx *core.Scope, route calendarRoute, _ func() int) base.NavPage {
		switch route.kind {
		case calRouteTaskDetail:
			return taskDetailPage(cx, state, &baseNavAdapter{nav: nav}, route.taskID, false, taskDraftSeed{})
		case calRouteTaskCreate:
			return taskDetailPage(cx, state, &baseNavAdapter{nav: nav}, 0, true, route.draft)
		default:
			return calendarMainPage(cx, state, nav)
		}
	})
}

// navPoper abstracts *base.Nav[taskRoute] vs calendar nav for taskDetailPage.
type detailNavigator interface {
	Pop(n int)
}

type baseNavAdapter struct {
	nav *base.Nav[calendarRoute]
}

func (a *baseNavAdapter) Pop(n int) {
	a.nav.Pop(n)
}

func calendarMainPage(cx *core.Scope, state *AppState, nav *base.Nav[calendarRoute]) base.NavPage {
	colors := ui.ColorsOf(cx)
	loc := state.locationUntracked()
	today := state.now().In(loc)

	selectedDay := core.NewSignal(cx, time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc))
	monthStart := core.NewSignal(cx, time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc))
	viewMode := core.NewSignal(cx, "month")   // month | week | day
	kindFilter := core.NewSignal(cx, "all")   // all | todo | caldav
	lastLoadedMonth := core.NewSignal(cx, "") // YYYY-MM

	// Load /api/calendar for the visible month whenever authenticated or month changes.
	cx.Effect(func() {
		if !state.authenticated.Get() {
			return
		}
		ms := monthStart.Get()
		key := ms.Format("2006-01")
		if lastLoadedMonth.GetUntracked() != key {
			lastLoadedMonth.Set(key)
			start := ms.AddDate(0, 0, -7)
			end := ms.AddDate(0, 1, 7)
			state.LoadCalendarRange(start, end)
		}
	})

	parseEventTime := func(raw string, allDay bool) (time.Time, bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return time.Time{}, false
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
			if t, err := time.ParseInLocation(layout, raw, state.location()); err == nil {
				return t.In(state.location()), true
			}
		}
		return time.Time{}, false
	}

	itemsForDay := func(day time.Time) []calendarAgendaItem {
		curLoc := state.location()
		dayY, dayM, dayD := day.Date()
		tasks := state.projectedTasks.Get()
		events := state.calendarEvents.Get()

		seenTaskIDs := make(map[int64]bool)
		var out []calendarAgendaItem

		for i := range tasks {
			t := tasks[i]
			if !domain.IsActive(t.Status) && t.Status != "completed" {
				continue
			}
			ref := domain.EffectiveDate(t)
			if ref == nil {
				continue
			}
			rLoc := ref.In(curLoc)
			if rLoc.Year() != dayY || rLoc.Month() != dayM || rLoc.Day() != dayD {
				continue
			}
			seenTaskIDs[t.ID] = true
			taskCopy := t

			startStr := "全天"
			endStr := ""
			if !t.AllDay && (rLoc.Hour() != 0 || rLoc.Minute() != 0) {
				startStr = rLoc.Format("15:04")
				if t.EndTime != nil {
					endStr = t.EndTime.In(curLoc).Format("15:04")
				}
			}
			var catColor, catName string
			if len(t.Categories) > 0 {
				catColor = t.Categories[0].Color
				catName = t.Categories[0].Name
			}

			out = append(out, calendarAgendaItem{
				id:         fmt.Sprintf("task:%d:%s", t.ID, t.InstanceID),
				task:       &taskCopy,
				title:      t.Title,
				startText:  startStr,
				endText:    endStr,
				sortTime:   rLoc,
				allDay:     t.AllDay || startStr == "全天",
				priority:   t.Priority,
				completed:  t.Status == "completed",
				readOnly:   t.ReadOnly,
				recurring:  t.Recurring(),
				catColor:   catColor,
				catName:    catName,
				isExternal: t.ReadOnly,
			})
		}

		for _, ev := range events {
			if ev.ExtendedProps.TaskID > 0 && seenTaskIDs[ev.ExtendedProps.TaskID] && !ev.ExtendedProps.ReadOnly {
				continue
			}
			st, ok := parseEventTime(ev.Start, ev.AllDay)
			if !ok {
				continue
			}
			if st.Year() != dayY || st.Month() != dayM || st.Day() != dayD {
				continue
			}
			startStr := "全天"
			endStr := ""
			if !ev.AllDay && (st.Hour() != 0 || st.Minute() != 0) {
				startStr = st.Format("15:04")
				if et, ok2 := parseEventTime(ev.End, false); ok2 {
					endStr = et.Format("15:04")
				}
			}
			var linked *api.Task
			if ev.ExtendedProps.TaskID > 0 {
				if t, ok2 := state.FindTask(ev.ExtendedProps.TaskID); ok2 {
					tc := t
					linked = &tc
				}
			}
			source := ev.ExtendedProps.Source
			if source == "" && ev.ExtendedProps.ReadOnly {
				source = "CalDAV"
			}
			out = append(out, calendarAgendaItem{
				id:         "ev:" + ev.ID,
				task:       linked,
				title:      ev.Title,
				startText:  startStr,
				endText:    endStr,
				sortTime:   st,
				allDay:     ev.AllDay || startStr == "全天",
				priority:   ev.ExtendedProps.Priority,
				completed:  ev.ExtendedProps.Status == "completed",
				readOnly:   ev.ExtendedProps.ReadOnly,
				source:     source,
				recurring:  ev.ExtendedProps.IsRecurring,
				isExternal: ev.ExtendedProps.ReadOnly,
			})
		}

		slices.SortStableFunc(out, func(a, b calendarAgendaItem) int {
			if a.allDay != b.allDay {
				if a.allDay {
					return -1
				}
				return 1
			}
			if a.sortTime.Before(b.sortTime) {
				return -1
			}
			if a.sortTime.After(b.sortTime) {
				return 1
			}
			return strings.Compare(a.title, b.title)
		})

		kf := kindFilter.Get()
		if kf == "all" {
			return out
		}
		var filtered []calendarAgendaItem
		for _, it := range out {
			if kf == "caldav" && it.isExternal {
				filtered = append(filtered, it)
			} else if kf == "todo" && !it.isExternal {
				filtered = append(filtered, it)
			}
		}
		return filtered
	}

	dotsForDay := func(y int, m time.Month, d int) (bool, bool, bool) {
		curLoc := state.location()
		now := state.now()
		var hasTask, hasEvent, hasOverdue bool
		for _, t := range state.projectedTasks.Get() {
			if !domain.IsActive(t.Status) && t.Status != "completed" {
				continue
			}
			ref := domain.EffectiveDate(t)
			if ref == nil {
				continue
			}
			r := ref.In(curLoc)
			if r.Year() == y && r.Month() == m && r.Day() == d {
				if t.ReadOnly {
					hasEvent = true
				} else {
					hasTask = true
				}
				if domain.IsOverdue(t, now, curLoc) {
					hasOverdue = true
				}
			}
		}
		for _, ev := range state.calendarEvents.Get() {
			st, ok := parseEventTime(ev.Start, ev.AllDay)
			if !ok {
				continue
			}
			if st.Year() == y && st.Month() == m && st.Day() == d {
				if ev.ExtendedProps.ReadOnly {
					hasEvent = true
				} else {
					hasTask = true
				}
			}
		}
		return hasTask, hasEvent, hasOverdue
	}

	stepDate := func(dir int) {
		sel := selectedDay.GetUntracked()
		switch viewMode.GetUntracked() {
		case "day":
			next := sel.AddDate(0, 0, dir)
			selectedDay.Set(next)
			monthStart.Set(time.Date(next.Year(), next.Month(), 1, 0, 0, 0, 0, next.Location()))
		case "week":
			next := sel.AddDate(0, 0, dir*7)
			selectedDay.Set(next)
			monthStart.Set(time.Date(next.Year(), next.Month(), 1, 0, 0, 0, 0, next.Location()))
		default:
			ms := monthStart.GetUntracked().AddDate(0, dir, 0)
			monthStart.Set(ms)
			selectedDay.Set(ms)
		}
		cx.PlayHaptic(core.HapticSelection)
	}

	jumpToday := func() {
		now := state.now().In(state.locationUntracked())
		d := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		cx.Batch(func() {
			selectedDay.Set(d)
			monthStart.Set(time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()))
		})
		cx.PlayHaptic(core.HapticSelection)
	}

	modeBtn := func(mode, label, testID string) core.Node {
		active := func() bool { return viewMode.Get() == mode }
		return base.Button{
			Label:  label + "视图",
			TestID: testID,
			OnPress: func(core.PressEvent) {
				viewMode.Set(mode)
				cx.PlayHaptic(core.HapticSelection)
			},
			Style: core.Style{
				Height:         core.Pt(24),
				Padding:        core.Symmetric(0, 8),
				CornerRadius:   6,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.Surface()}
				}
				return core.Style{Background: core.Transparent}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 11.5, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{Color: colors.Text(), FontWeight: ui.Semibold}
						}
						return core.Style{Color: colors.Muted()}
					},
				},
			},
		}
	}

	filterPill := func(key, label string) core.Node {
		active := func() bool { return kindFilter.Get() == key }
		return base.Button{
			Label: label,
			OnPress: func(core.PressEvent) {
				kindFilter.Set(key)
				cx.PlayHaptic(core.HapticSelection)
			},
			Style: core.Style{
				Padding:      core.Symmetric(2, 8),
				CornerRadius: 6,
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: accentSoftColor(cx)}
				}
				return core.Style{Background: core.Transparent}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 11, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{Color: colors.Accent(), FontWeight: ui.Semibold}
						}
						return core.Style{Color: colors.Muted()}
					},
				},
			},
		}
	}

	header := core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        6,
			MinHeight:  core.Pt(46),
			Padding:    core.Edges{Top: 4, Right: 12, Bottom: 4, Left: 16},
			Borders:    core.Edges{Bottom: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   colors.Background(),
				BorderColors: core.EdgeColors{Bottom: colors.Line()},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					if viewMode.Get() == "day" {
						return selectedDay.Get().Format("1月2日")
					}
					return fmt.Sprintf("%d月", monthStart.Get().Month())
				},
				Style:     core.Style{FontSize: 19, FontWeight: ui.Semibold},
				StyleFunc: ui.Colored(colors.Text),
			},
			core.Text{
				ContentFunc: func() string {
					if viewMode.Get() == "day" {
						weekdays := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
						return weekdays[selectedDay.Get().Weekday()]
					}
					return fmt.Sprintf("%d", monthStart.Get().Year())
				},
				Style:     core.Style{FontSize: 12.5, Margin: core.Edges{Top: 2}},
				StyleFunc: ui.Colored(colors.Muted),
			},
			ui.IconButton{
				Icon:    lucide.ChevronLeft,
				Label:   "上一时段",
				Size:    28,
				Tint:    colors.Muted,
				OnPress: func() { stepDate(-1) },
			},
			ui.IconButton{
				Icon:    lucide.ChevronRight,
				Label:   "下一时段",
				Size:    28,
				Tint:    colors.Muted,
				OnPress: func() { stepDate(1) },
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			base.Button{
				Label:  "今天",
				TestID: "calendar-today-btn",
				OnPress: func(core.PressEvent) {
					jumpToday()
				},
				Style: core.Style{
					Height:         core.Pt(26),
					Padding:        core.Symmetric(0, 9),
					CornerRadius:   6,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				StyleFunc: func() core.Style { return core.Style{Background: accentSoftColor(cx)} },
				Children: []core.Node{
					core.Text{
						Content:   "今天",
						Style:     core.Style{FontSize: 11.5, FontWeight: ui.Semibold},
						StyleFunc: ui.Colored(colors.Accent),
					},
				},
			},
			core.View{
				Style: core.Style{
					Direction:    core.Row,
					Padding:      core.All(2),
					CornerRadius: 8,
				},
				StyleFunc: ui.Filled(colors.Inset),
				Children: []core.Node{
					modeBtn("month", "月", "calendar-mode-month"),
					modeBtn("week", "周", "calendar-mode-week"),
					modeBtn("day", "日", "calendar-mode-day"),
				},
			},
			ui.IconButton{
				Icon:   lucide.Plus,
				Label:  "在该日新建任务",
				TestID: "calendar-add-btn",
				Size:   32,
				Tint:   colors.Accent,
				OnPress: func() {
					d := selectedDay.GetUntracked()
					nav.Push(calendarRoute{
						kind: calRouteTaskCreate,
						draft: taskDraftSeed{
							dueDate: &d,
						},
					})
				},
			},
		},
	}

	agendaRow := func(item calendarAgendaItem) core.Node {
		barColor := func() core.Color {
			if item.isExternal {
				return colors.Warn()
			}
			if item.completed {
				return colors.Up()
			}
			if item.priority >= 3 {
				return colors.Danger()
			}
			return colors.Accent()
		}

		return base.Button{
			Label: item.title,
			OnPress: func(core.PressEvent) {
				if item.task != nil {
					nav.Push(calendarRoute{kind: calRouteTaskDetail, taskID: item.task.ID})
				} else if item.isExternal {
					state.ToastInfo("外部日历日程 · 只读视图")
				}
			},
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignStart,
				Padding:    core.Edges{Top: 10, Right: 16, Bottom: 10, Left: 16},
				Gap:        10,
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
				// Left Time Column
				core.View{
					Style: core.Style{Width: core.Pt(46), AlignItems: core.AlignEnd, Gap: 2, Padding: core.Edges{Top: 1}},
					Children: []core.Node{
						core.Text{
							Content: item.startText,
							Style:   core.Style{FontSize: 12.5, FontWeight: ui.Semibold},
							StyleFunc: func() core.Style {
								if item.completed {
									return core.Style{Color: colors.Faint()}
								}
								if !item.allDay {
									return core.Style{Color: colors.Accent()}
								}
								return core.Style{Color: colors.Muted()}
							},
						},
						core.Show{
							When: func() bool { return item.endText != "" },
							Then: func(*core.Scope) core.Node {
								return core.Text{
									Content:   item.endText,
									Style:     core.Style{FontSize: 10.5},
									StyleFunc: ui.Colored(colors.Faint),
								}
							},
						},
					},
				},

				// 3pt Colored Vertical Indicator
				core.View{
					Style: core.Style{
						Width:        core.Pt(3),
						MinHeight:    core.Pt(34),
						CornerRadius: 2,
						Margin:       core.Edges{Top: 2},
					},
					StyleFunc: ui.Filled(barColor),
				},

				// Optional Completion Check Circle for Writable Tasks
				core.Show{
					When: func() bool { return item.task != nil && !item.readOnly },
					Then: func(*core.Scope) core.Node {
						return base.Button{
							Label: "切换完成 " + item.title,
							OnPress: func(core.PressEvent) {
								if item.task != nil {
									state.ToggleTaskStatus(*item.task)
								}
							},
							Style: core.Style{
								Width:          core.Pt(26),
								Height:         core.Pt(26),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							},
							Children: []core.Node{
								core.View{
									Style: core.Style{
										Width:          core.Pt(18),
										Height:         core.Pt(18),
										CornerRadius:   9,
										BorderWidth:    1.6,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									},
									StyleFunc: func() core.Style {
										if item.completed {
											return core.Style{Background: colors.Up(), BorderColor: colors.Up()}
										}
										rim := colors.Track()
										if item.priority > 0 {
											rim = priorityColor(cx, item.priority)
										}
										return core.Style{Background: core.Transparent, BorderColor: rim}
									},
									Children: []core.Node{
										core.Show{
											When: func() bool { return item.completed },
											Then: func(*core.Scope) core.Node {
												return ui.Icon(lucide.Check, 11, colors.OnAccent)
											},
										},
									},
								},
							},
						}
					},
				},

				// Title + Meta Tags
				core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 4},
					Children: []core.Node{
						core.Text{
							Content:  item.title,
							MaxLines: 2,
							Style:    core.Style{FontSize: 14.5, LineHeight: 20, FontWeight: ui.Medium},
							StyleFunc: func() core.Style {
								if item.completed {
									return core.Style{Color: colors.Faint(), TextDecoration: core.TextDecorationLineThrough}
								}
								return core.Style{Color: colors.Text()}
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
							Children: []core.Node{
								core.Show{
									When: func() bool { return item.isExternal },
									Then: func(*core.Scope) core.Node {
										src := item.source
										if src == "" {
											src = "外部日程"
										}
										return core.View{
											Style:     core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 4},
											StyleFunc: func() core.Style { return core.Style{Background: ui.TintsOf(cx).Warn()} },
											Children: []core.Node{
												core.Text{
													Content:   src + " · 只读",
													Style:     core.Style{FontSize: 10.5, FontWeight: ui.Medium},
													StyleFunc: ui.Colored(colors.Warn),
												},
											},
										}
									},
								},
								core.Show{
									When: func() bool { return item.priority > 0 },
									Then: func(*core.Scope) core.Node {
										pColor := func() core.Color { return priorityColor(cx, item.priority) }
										return core.View{
											Style:     core.Style{Padding: core.Symmetric(1, 5), CornerRadius: 4},
											StyleFunc: func() core.Style { return core.Style{Background: ui.Alpha(pColor(), 0.12)} },
											Children: []core.Node{
												core.Text{
													Content:   domain.PriorityLabel(item.priority) + "优",
													Style:     core.Style{FontSize: 10.5, FontWeight: ui.Semibold},
													StyleFunc: ui.Colored(pColor),
												},
											},
										}
									},
								},
								core.Show{
									When: func() bool { return item.catName != "" },
									Then: func(*core.Scope) core.Node {
										return core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
											Children: []core.Node{
												core.View{
													Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
													StyleFunc: func() core.Style {
														return core.Style{Background: softenCategoryColor(cx, item.catColor)}
													},
												},
												core.Text{
													Content:   item.catName,
													Style:     core.Style{FontSize: 11.5},
													StyleFunc: ui.Colored(colors.Muted),
												},
											},
										}
									},
								},
								core.Show{
									When: func() bool { return item.recurring },
									Then: func(*core.Scope) core.Node {
										return core.Text{
											Content:   "↻ 重复",
											Style:     core.Style{FontSize: 11.5},
											StyleFunc: ui.Colored(colors.Accent),
										}
									},
								},
							},
						},
					},
				},
			},
		}
	}

	return v5Page(cx, "calendar-page", nil, header,
		// Full-bleed Month / Week Grid (hidden in Day-only mode)
		core.Show{
			When: func() bool { return viewMode.Get() != "day" },
			Then: func(cx *core.Scope) core.Node {
				return fullBleedCalendarGrid(cx, calendarGridOptions{
					MonthStart:  monthStart.Get,
					SelectedDay: selectedDay.Get,
					Today: func() time.Time {
						return state.now().In(state.location())
					},
					WeekOnly:   func() bool { return viewMode.Get() == "week" },
					DotsForDay: dotsForDay,
					OnSelect: func(d time.Time) {
						selectedDay.Set(d)
						monthStart.Set(time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, d.Location()))
					},
				})
			},
		},

		// Slim #F8FAFC Selected-Day Strip + Kind Filter Pills
		core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(32),
				Padding:        core.Symmetric(4, 16),
				Borders:        core.Edges{Bottom: 1},
			},
			StyleFunc: func() core.Style {
				return core.Style{
					Background:   colors.Inset(),
					BorderColors: core.EdgeColors{Bottom: colors.Line()},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string {
						d := selectedDay.Get()
						weekdays := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
						n := len(itemsForDay(d))
						return fmt.Sprintf("%d月%d日 %s · %d 项", int(d.Month()), d.Day(), weekdays[d.Weekday()], n)
					},
					Style:     core.Style{FontSize: 12, FontWeight: ui.Semibold},
					StyleFunc: ui.Colored(colors.Text),
				},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
					Children: []core.Node{
						filterPill("all", "全部"),
						filterPill("todo", "待办"),
						filterPill("caldav", "日程"),
					},
				},
			},
		},

		// Agenda Scroll List
		smoothRefreshScroll(cx, smoothRefreshScrollOptions{
			RefreshTestID: "calendar-refresh",
			ScrollTestID:  "calendar-scroll",
			OnRefresh: func() {
				ms := monthStart.GetUntracked()
				state.Refresh(true)
				state.LoadCalendarRange(ms.AddDate(0, 0, -7), ms.AddDate(0, 1, 7))
			},
			Refreshing: state.refreshing.Get,
			Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					items := itemsForDay(selectedDay.Get())
					if len(items) == 0 {
						return core.View{
							TestID: "calendar-empty",
							Style: core.Style{
								Padding:        core.Symmetric(48, 24),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Gap:            10,
							},
							Children: []core.Node{
								ui.Icon(lucide.Calendar, 32, colors.Faint),
								core.Text{
									Content:   "这一天暂无日程或待办",
									Style:     core.Style{FontSize: 15, FontWeight: ui.Medium},
									StyleFunc: ui.Colored(colors.Text),
								},
								ui.Button{
									Text:    "在此日添加任务",
									Icon:    lucide.Plus,
									Variant: ui.ButtonPrimary,
									OnPress: func() {
										d := selectedDay.GetUntracked()
										nav.Push(calendarRoute{
											kind:  calRouteTaskCreate,
											draft: taskDraftSeed{dueDate: &d},
										})
									},
									Style: core.Style{Height: core.Pt(38), CornerRadius: 8},
								},
							},
						}
					}
					rows := make([]core.Node, 0, len(items))
					for _, it := range items {
						rows = append(rows, agendaRow(it))
					}
					return core.View{
						Style:    core.Style{Padding: core.Edges{Bottom: 32}},
						Children: rows,
					}
				}),
			},
		}),
	)
}
