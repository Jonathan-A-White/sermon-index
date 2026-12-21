package rephilnum

import (
	"reflect"
	"testing"
)

func TestPrinted(t *testing.T) {
	for title, want := range map[string]int{
		"Morning RePhil #480": 480, "Morning RePhil 12": 12, "Morning RePhil": 0,
		"Morning RePhil Special": 0, "Morning RePhil - #7": 7, "": 0,
	} {
		if got := Printed(title); got != want {
			t.Errorf("Printed(%q) = %d, want %d", title, got, want)
		}
	}
}

// An unnumbered episode is the next after the highest before it, never its
// place in the list; with none before it, its place.
func TestCountAfterTheHighestBefore(t *testing.T) {
	got, counted := Count([]int{0, 479, 480, 481, 0, 0})
	if want := []int{1, 479, 480, 481, 482, 483}; !reflect.DeepEqual(got, want) {
		t.Errorf("numbers %v, want %v", got, want)
	}
	if want := []bool{true, false, false, false, true, true}; !reflect.DeepEqual(counted, want) {
		t.Errorf("counted %v, want %v", counted, want)
	}
}

// A number a title prints later is never given to a counted episode.
func TestCountSkipsPrintedNumbers(t *testing.T) {
	got, _ := Count([]int{480, 0, 481, 483})
	if want := []int{480, 482, 481, 483}; !reflect.DeepEqual(got, want) {
		t.Errorf("numbers %v, want %v", got, want)
	}
}
