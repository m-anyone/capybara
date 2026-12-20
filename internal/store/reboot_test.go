package store

import (
	"reflect"
	"testing"
)

func TestRebootPlanValidation(t *testing.T) {
	defaults := RebootPlan{Time: "04:00", Days: []int{1, 2, 3, 4, 5, 6, 7}}
	if got := DefaultRebootPlan(); !reflect.DeepEqual(got, defaults) {
		t.Fatalf("defaults: %+v", got)
	}
	for _, p := range []RebootPlan{
		{true, "", []int{1}}, {true, "4:00", []int{7}}, {true, "23:60", []int{3}},
		{true, "24:00", []int{4}}, {true, "01:02:03", []int{2}}, {false, "xx:yy", []int{1}},
		{true, "00:00", nil}, {true, "00:00", []int{0}}, {true, "00:00", []int{8}},
		{true, "00:00", []int{1, 7, 1}},
	} {
		if p.Valid() {
			t.Errorf("accepted invalid reboot plan: %+v", p)
		}
	}
	for _, at := range []string{"00:00", "23:59"} {
		p := RebootPlan{true, at, []int{7, 1, 3}}
		if !p.Valid() {
			t.Errorf("rejected valid reboot plan: %+v", p)
		}
	}
}
