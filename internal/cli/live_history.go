//go:build darwin || linux

package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tmszcncl/kiu_go/internal/pool"
)

const (
	ansiReset = "\x1b[0m"
	ansiDim   = "\x1b[2m"
	ansiRed   = "\x1b[31m"
	ansiGreen = "\x1b[32m"
)

func formatLiveStatus(snapshot pool.Snapshot, cpu map[int]float64, results []pool.Result, historyErr error, height, offset int) (string, int) {
	var frame strings.Builder
	if height <= 1 {
		return "", 0
	}
	rows := height - 1 // The controls use one line.
	if rows >= 10 {
		rows -= writeQueueSummary(&frame, snapshot)
	} else {
		fmt.Fprintf(&frame, "Kiu — %s\n", pool.DisplayText(snapshot.Host))
		rows--
	}
	historyRows := 0
	if len(results) > 0 || historyErr != nil {
		historyRows = 2
	}
	tasks := len(snapshot.Running) + len(snapshot.Waiting)
	if tasks > 0 && rows >= historyRows+3 {
		if rows >= historyRows+5 || tasks <= rows-historyRows-3 {
			frame.WriteByte('\n')
			rows--
		}
		capacity := rows - historyRows - 2
		showOmitted := tasks > capacity && capacity > 1
		if showOmitted {
			capacity--
		}
		shown := snapshot
		shown.Running = shown.Running[:min(capacity, len(shown.Running))]
		shown.Waiting = shown.Waiting[:min(capacity-len(shown.Running), len(shown.Waiting))]
		writeTaskTable(&frame, shown, cpu)
		rows -= 2 + len(shown.Running) + len(shown.Waiting)
		if showOmitted {
			fmt.Fprintf(&frame, "… %d more jobs · kiu status\n", tasks-capacity)
			rows--
		}
	} else if tasks == 0 && snapshot.SlotOccupied && rows > historyRows {
		frame.WriteString("Job active; details unavailable.\n")
		rows--
	}
	if historyRows == 0 {
		return frame.String(), 0
	}
	if rows == 0 {
		return frame.String(), 0
	}
	if historyErr != nil {
		fmt.Fprintf(&frame, "History unavailable · %s\n", pool.DisplayText(historyErr.Error()))
		return frame.String(), 0
	}

	columns := rows >= 5 && height >= 12
	if columns {
		frame.WriteString("\n\n")
		rows -= 2
	}
	pageSize := max(0, rows-historyHeaderRows(columns))
	offset = min(max(0, offset), maxHistoryOffset(results, pageSize))
	if pageSize == 0 {
		offset = 0
	}
	frame.WriteString(formatHistory(results, offset, rows, columns, liveColorEnabled()))
	return frame.String(), offset
}

func maxHistoryOffset(results []pool.Result, pageSize int) int {
	if pageSize <= 0 || len(results) == 0 {
		return 0
	}
	used := 0
	start := len(results) - 1
	for i := len(results) - 1; i >= 0; i-- {
		needed := 1
		if i < len(results)-1 && historyDay(results[i]) != historyDay(results[i+1]) {
			needed++
		}
		if used+needed > pageSize {
			break
		}
		used += needed
		start = i
	}
	return start
}

func historyDay(result pool.Result) string {
	if result.FinishedAt.IsZero() {
		return ""
	}
	return result.FinishedAt.Local().Format("2006-01-02")
}

func liveColorEnabled() bool {
	return os.Getenv("NO_COLOR") == ""
}

func historyHeaderRows(columns bool) int {
	if columns {
		return 2
	}
	return 1
}

func formatHistory(results []pool.Result, offset, rows int, columns, color bool) string {
	var output strings.Builder
	budget := rows - historyHeaderRows(columns)
	end := offset
	used := 0
	for i := offset; i < len(results); i++ {
		needed := 1
		if i > offset && historyDay(results[i]) != historyDay(results[i-1]) {
			needed++
		}
		if used+needed > budget {
			break
		}
		used += needed
		end = i + 1
	}
	switch {
	case len(results) == 0:
		return ""
	case end <= offset:
		fmt.Fprintf(&output, "History — %d\n", len(results))
	default:
		if end-offset == len(results) {
			output.WriteString("History\n")
		} else {
			fmt.Fprintf(&output, "History — %d–%d of %d  ·  ↑/↓ or j/k\n", offset+1, end, len(results))
		}
		type historyRow struct {
			day, finished, outcome, colorCode, duration, name string
		}
		visible := make([]historyRow, 0, end-offset)
		finishedWidth, outcomeWidth, durationWidth := 0, 0, 0
		if columns {
			finishedWidth = len("FINISHED")
			outcomeWidth = len("RESULT")
			durationWidth = len("DURATION")
		}
		for _, result := range results[offset:end] {
			finished := formatFinishedAt(result.FinishedAt)
			outcome, colorCode, duration := resultDetails(result)
			row := historyRow{
				day:       historyDay(result),
				finished:  finished,
				outcome:   outcome,
				colorCode: colorCode,
				duration:  duration,
				name:      pool.DisplayText(result.Name),
			}
			visible = append(visible, row)
			finishedWidth = max(finishedWidth, len(row.finished))
			outcomeWidth = max(outcomeWidth, len(row.outcome))
			durationWidth = max(durationWidth, len(row.duration))
		}
		if columns {
			fmt.Fprintf(&output, "%-*s  %-*s  %-*s  %s\n",
				finishedWidth, "FINISHED",
				outcomeWidth, "RESULT",
				durationWidth, "DURATION",
				"NAME",
			)
		}
		for i, row := range visible {
			if i > 0 && row.day != visible[i-1].day {
				output.WriteByte('\n')
			}
			outcomeText := row.outcome
			if color && row.colorCode != "" {
				outcomeText = row.colorCode + row.outcome + ansiReset
			}
			outcomePad := strings.Repeat(" ", outcomeWidth-len(row.outcome))
			fmt.Fprintf(&output, "%-*s  %s%s  %-*s  %s\n",
				finishedWidth, row.finished,
				outcomeText, outcomePad,
				durationWidth, row.duration,
				row.name,
			)
		}
	}
	return output.String()
}

func formatFinishedAt(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func resultDetails(result pool.Result) (outcome, colorCode, duration string) {
	switch result.Outcome {
	case pool.OutcomeExited:
		if result.ExitCode == 0 {
			outcome = "passed"
			colorCode = ansiGreen
		} else {
			outcome = fmt.Sprintf("failed (exit %d)", result.ExitCode)
			colorCode = ansiRed
		}
	case pool.OutcomeCancelled:
		outcome = "cancelled"
		colorCode = ansiDim
	case pool.OutcomeSignalled:
		outcome = fmt.Sprintf("terminated (exit %d)", result.ExitCode)
		colorCode = ansiRed
	default:
		outcome = fmt.Sprintf("Kiu error (exit %d)", result.ExitCode)
		colorCode = ansiRed
	}
	duration = "not started"
	if result.StartedAt != nil {
		duration = max(0, result.FinishedAt.Sub(*result.StartedAt)).Round(time.Second).String()
	}
	return outcome, colorCode, duration
}
