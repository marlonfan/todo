package app

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

type calendarGridOptions struct {
	MonthStart  func() time.Time
	SelectedDay func() time.Time
	Today       func() time.Time
	WeekOnly    func() bool
	DotsForDay  func(year int, month time.Month, day int) (hasTask bool, hasEvent bool, hasOverdue bool)
	OnSelect    func(day time.Time)
	Compact     bool
}

// fullBleedCalendarGrid renders a responsive 7-column Monday-first calendar grid
// that spans 100% of its container width with crisp V5 Tech Blue selection and event dots.
func fullBleedCalendarGrid(cx *core.Scope, opts calendarGridOptions) core.Node {
	colors := ui.ColorsOf(cx)
	weekdays := []string{"一", "二", "三", "四", "五", "六", "日"}

	cellHeight := core.Pt(42)
	dayFontSize := core.Points(14)
	if opts.Compact {
		cellHeight = core.Pt(36)
		dayFontSize = core.Points(13.5)
	}

	weekdayRow := core.View{
		Style: core.Style{
			Direction: core.Row,
			Width:     core.Pct(100),
			Padding:   core.Edges{Top: 4, Right: 8, Bottom: 4, Left: 8},
		},
		Children: func() []core.Node {
			nodes := make([]core.Node, 0, 7)
			for i, w := range weekdays {
				idx := i
				nodes = append(nodes, core.View{
					Style: core.Style{
						FlexGrow:   1,
						FlexBasis:  core.Pt(0),
						AlignItems: core.AlignCenter,
					},
					Children: []core.Node{
						core.Text{
							Content: w,
							Style:   core.Style{FontSize: 11.5, FontWeight: ui.Medium},
							StyleFunc: func() core.Style {
								sel := opts.SelectedDay()
								selIdx := (int(sel.Weekday()) + 6) % 7
								if selIdx == idx {
									return core.Style{Color: colors.Accent(), FontWeight: ui.Semibold}
								}
								return core.Style{Color: colors.Faint()}
							},
						},
					},
				})
			}
			return nodes
		}(),
	}

	dayCell := func(cellDayFunc func() (day time.Time, inMonth bool)) core.Node {
		return base.Button{
			LabelFunc: func() string {
				d, _ := cellDayFunc()
				return d.Format("2006-01-02")
			},
			OnPress: func(core.PressEvent) {
				d, _ := cellDayFunc()
				cx.PlayHaptic(core.HapticSelection)
				if opts.OnSelect != nil {
					opts.OnSelect(d)
				}
			},
			Style: core.Style{
				FlexGrow:       1,
				FlexBasis:      core.Pt(0),
				Height:         cellHeight,
				CornerRadius:   10,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            2,
				Margin:         core.Symmetric(1, 2),
			},
			StyleFunc: func() core.Style {
				d, _ := cellDayFunc()
				sel := opts.SelectedDay()
				tod := opts.Today()
				if sameCalendarDate(d, sel) {
					return core.Style{Background: colors.AccentFill()}
				}
				if sameCalendarDate(d, tod) {
					return core.Style{Background: accentSoftColor(cx)}
				}
				return core.Style{
					Background: core.Transparent,
					Active:     &core.Style{Background: colors.Hover()},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string {
						d, _ := cellDayFunc()
						return fmt.Sprintf("%d", d.Day())
					},
					Style: core.Style{FontSize: dayFontSize, LineHeight: dayFontSize + 3, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						d, inMonth := cellDayFunc()
						sel := opts.SelectedDay()
						tod := opts.Today()
						if sameCalendarDate(d, sel) {
							return core.Style{Color: colors.OnAccent(), FontWeight: ui.Semibold}
						}
						if sameCalendarDate(d, tod) {
							return core.Style{Color: colors.Accent(), FontWeight: ui.Semibold}
						}
						if !inMonth {
							return core.Style{Color: colors.Faint()}
						}
						return core.Style{Color: colors.Text()}
					},
				},
				// Tiny status dot row under day number
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3, Height: core.Pt(5)},
					Children: []core.Node{
						core.View{
							Style: core.Style{Width: core.Pt(4), Height: core.Pt(4), CornerRadius: 2},
							StyleFunc: func() core.Style {
								if opts.DotsForDay == nil {
									return core.Style{Display: core.DisplayNone}
								}
								d, _ := cellDayFunc()
								hasTask, hasEvent, hasOverdue := opts.DotsForDay(d.Year(), d.Month(), d.Day())
								if !hasTask && !hasEvent && !hasOverdue {
									return core.Style{Display: core.DisplayNone}
								}
								if sameCalendarDate(d, opts.SelectedDay()) {
									return core.Style{Background: colors.OnAccent()}
								}
								if hasOverdue {
									return core.Style{Background: colors.Danger()}
								}
								if hasEvent && !hasTask {
									return core.Style{Background: colors.Warn()}
								}
								return core.Style{Background: colors.Accent()}
							},
						},
						core.View{
							Style: core.Style{Width: core.Pt(4), Height: core.Pt(4), CornerRadius: 2},
							StyleFunc: func() core.Style {
								if opts.DotsForDay == nil {
									return core.Style{Display: core.DisplayNone}
								}
								d, _ := cellDayFunc()
								hasTask, hasEvent, _ := opts.DotsForDay(d.Year(), d.Month(), d.Day())
								if !(hasTask && hasEvent) {
									return core.Style{Display: core.DisplayNone}
								}
								if sameCalendarDate(d, opts.SelectedDay()) {
									return core.Style{Background: ui.Alpha(colors.OnAccent(), 0.72)}
								}
								return core.Style{Background: colors.Warn()}
							},
						},
					},
				},
			},
		}
	}

	gridStart := func() time.Time {
		if opts.WeekOnly != nil && opts.WeekOnly() {
			sel := opts.SelectedDay()
			offset := (int(sel.Weekday()) + 6) % 7
			return time.Date(sel.Year(), sel.Month(), sel.Day(), 0, 0, 0, 0, sel.Location()).AddDate(0, 0, -offset)
		}
		ms := opts.MonthStart()
		first := time.Date(ms.Year(), ms.Month(), 1, 0, 0, 0, 0, ms.Location())
		offset := (int(first.Weekday()) + 6) % 7
		return first.AddDate(0, 0, -offset)
	}

	weekRow := func(rowIdx int) core.Node {
		cells := make([]core.Node, 0, 7)
		for col := 0; col < 7; col++ {
			offset := rowIdx*7 + col
			cells = append(cells, dayCell(func() (time.Time, bool) {
				start := gridStart()
				d := start.AddDate(0, 0, offset)
				ms := opts.MonthStart()
				if opts.WeekOnly != nil && opts.WeekOnly() {
					return d, d.Month() == opts.SelectedDay().Month()
				}
				return d, d.Month() == ms.Month() && d.Year() == ms.Year()
			}))
		}
		return core.View{
			Style: core.Style{
				Direction: core.Row,
				Width:     core.Pct(100),
				Padding:   core.Symmetric(0, 8),
			},
			Children: cells,
		}
	}

	rows := make([]core.Node, 0, 7)
	rows = append(rows, weekdayRow)
	rows = append(rows, weekRow(0))
	for r := 1; r < 6; r++ {
		rowNum := r
		rows = append(rows, core.Show{
			When: func() bool {
				if opts.WeekOnly != nil && opts.WeekOnly() {
					return false
				}
				if rowNum < 4 {
					return true
				}
				// Hide trailing 6th week row if completely outside the month
				ms := opts.MonthStart()
				rowStart := gridStart().AddDate(0, 0, rowNum*7)
				return rowStart.Month() == ms.Month() || rowNum < 5 && rowStart.AddDate(0, 0, 6).Month() == ms.Month()
			},
			Then: func(*core.Scope) core.Node {
				return weekRow(rowNum)
			},
		})
	}

	return core.View{
		Style: core.Style{
			Width:   core.Pct(100),
			Padding: core.Edges{Bottom: 6},
			Borders: core.Edges{Bottom: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   colors.Background(),
				BorderColors: core.EdgeColors{Bottom: colors.Line()},
			}
		},
		Children: rows,
	}
}

func sameCalendarDate(a, b time.Time) bool {
	return a.Year() == b.Year() && a.Month() == b.Month() && a.Day() == b.Day()
}
