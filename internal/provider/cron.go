// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// cronPart is one entry of a cron field: *, 5 or 1-5, each with a step or
// without.
var cronPart = regexp.MustCompile(`^(\*|\d{1,2}(?:-\d{1,2})?)(?:/(\d{1,2}))?$`)

// cronField is a field that was read: the values it matches, ascending, and
// whether it says anything (a bare * does not).
type cronField struct {
	values     []int
	restricted bool
}

func readCronField(field, label string, lowest, highest int) (cronField, error) {
	out := cronField{restricted: true}
	for _, part := range strings.Split(field, ",") {
		match := cronPart.FindStringSubmatch(part)
		if match == nil {
			return out, fmt.Errorf("the %s field %q is not *, a number, a range or a step of one", label, field)
		}
		step := 1
		if match[2] != "" {
			step, _ = strconv.Atoi(match[2])
		}
		if step < 1 {
			return out, fmt.Errorf("the %s field %q has a step of 0", label, field)
		}
		from, to := lowest, highest
		if match[1] != "*" {
			first, last, isRange := strings.Cut(match[1], "-")
			from, _ = strconv.Atoi(first)
			switch {
			case isRange:
				to, _ = strconv.Atoi(last)
			case match[2] == "": // 5/10 means from 5, every 10
				to = from
			}
		} else if step == 1 {
			out.restricted = false
		}
		if from < lowest || to > highest || from > to {
			return out, fmt.Errorf("the %s field %q is outside %d-%d", label, field, lowest, highest)
		}
		for v := from; v <= to; v += step {
			out.values = append(out.values, v)
		}
	}
	slices.Sort(out.values)
	out.values = slices.Compact(out.values)
	return out, nil
}

// checkCron says what is wrong with a five-field cron expression the way the
// platform would: it must be one, run at some time, and leave at least
// minGap minutes between two runs.
func checkCron(expression string, minGap int) error {
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		return errors.New("the schedule is a five-field cron expression, for example 30 2 * * *")
	}
	bounds := []struct {
		label           string
		lowest, highest int
	}{{"minute", 0, 59}, {"hour", 0, 23}, {"day of month", 1, 31}, {"month", 1, 12}, {"day of week", 0, 7}}
	read := make([]cronField, len(bounds))
	for i, b := range bounds {
		var err error
		if read[i], err = readCronField(fields[i], b.label, b.lowest, b.highest); err != nil {
			return err
		}
	}
	minutes, hours, days, months, weekdays := read[0], read[1], read[2], read[3], read[4]
	runs := false
	for day := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC); !runs && day.Year() < 2029; day = day.AddDate(0, 0, 1) {
		onDay := slices.Contains(days.values, day.Day())
		weekday := int(day.Weekday())
		onWeekday := slices.Contains(weekdays.values, weekday) || (weekday == 0 && slices.Contains(weekdays.values, 7))
		matches := onDay && onWeekday
		if days.restricted && weekdays.restricted { // either is enough, as cron has it
			matches = onDay || onWeekday
		}
		runs = matches && slices.Contains(months.values, int(day.Month()))
	}
	if !runs {
		return errors.New("this schedule never runs")
	}
	var slots []int
	for _, h := range hours.values {
		for _, m := range minutes.values {
			slots = append(slots, h*60+m)
		}
	}
	previous := slots[len(slots)-1] - 24*60
	for _, slot := range slots {
		if slot-previous < minGap {
			return fmt.Errorf("at most one run every %d minutes", minGap)
		}
		previous = slot
	}
	return nil
}

// cronText is an expression as the platform keeps it, with single spaces.
func cronText(expression string) string { return strings.Join(strings.Fields(expression), " ") }
