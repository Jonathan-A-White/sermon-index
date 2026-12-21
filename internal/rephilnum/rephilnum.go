// Package rephilnum gives the numbers of the Morning RePhil episodes in
// data/morning-rephil.jsonl. tools/brookfield-youtube (from the channel's
// list) and tools/subsplash-notes browse (from the church's series page)
// both write that file, and both number an episode through this package, so
// the same file gets the same numbers from either.
//
// A number is the one an episode's title prints. An episode whose title prints
// none is counted: the next after the highest number of the episodes before it
// (its place in the order, 1 being the oldest, only when none comes before it),
// skipping every number a title prints and every number already given. It is
// never numbered by its place in a list of all the episodes. A counted number
// is not kept from one run to the next: it is counted again each run, whether
// the line holds a share link or not.
package rephilnum

import (
	"regexp"
	"strconv"
)

var (
	afterName = regexp.MustCompile(`(?i)morning\s+rephil[^\d]{0,5}(\d+)`)
	afterHash = regexp.MustCompile(`#\s*(\d+)`)
)

// Printed is the number a title prints, 0 when it prints none.
func Printed(title string) int {
	m := afterName.FindStringSubmatch(title)
	if m == nil {
		m = afterHash.FindStringSubmatch(title)
	}
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	if n < 0 {
		return 0
	}
	return n
}

// Count numbers a run of episodes given oldest first: printed[i] is the
// number episode i's title prints, 0 for none. It returns each episode's
// number and whether it was counted.
func Count(printed []int) (numbers []int, counted []bool) {
	reserved := map[int]bool{}
	for _, p := range printed {
		if p > 0 {
			reserved[p] = true
		}
	}
	given := map[int]bool{}
	highest := 0
	numbers, counted = make([]int, len(printed)), make([]bool, len(printed))
	for i, p := range printed {
		n := p
		if n == 0 {
			counted[i] = true
			n = highest + 1
			if highest == 0 {
				n = i + 1
			}
			for reserved[n] || given[n] {
				n++
			}
		}
		if n > highest {
			highest = n
		}
		given[n] = true
		numbers[i] = n
	}
	return numbers, counted
}
