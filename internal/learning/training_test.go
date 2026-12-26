package learning

import (
	"fmt"
	"slices"
	"testing"
)

func examples(n int) []Example {
	var out []Example
	for i := 1; i <= n; i++ {
		q := fmt.Sprintf("雨夜里的第%d号来信", i)
		title := "消失的时钟"
		if i%2 == 0 {
			title = q
		}
		out = append(out, Example{int64(1 + i%5), int64(i), q, title, "过了午夜", i%2 == 0})
	}
	return out
}
func TestTrainAndQuarantine(t *testing.T) {
	data := examples(200)
	r := Train(data)
	if !r.Ready || r.Kept != r.Positive || r.FalsePositive != 0 || r.Unique != 200 {
		t.Fatalf("%+v", r)
	}
	slices.Reverse(data)
	if Train(data) != r || Train(append(data, data[0])) != r {
		t.Fatal("unstable ordering or duplicates")
	}
	bad := data[0]
	bad.Helpful = !bad.Helpful
	filtered := Train(append(data, bad))
	if filtered.Conflicts != 1 || filtered.Unique != 199 {
		t.Fatal(filtered)
	}
	if Train(data[:5]).Ready {
		t.Fatal("small set")
	}
	for i := range data {
		data[i].Owner = 1
	}
	if Train(data).Ready {
		t.Fatal("one owner")
	}
}
func TestSplitPreventsChainLeakage(t *testing.T) {
	data := examples(64)
	for i := 1; i < len(data); i++ {
		if i%2 == 0 {
			data[i].Query = data[i-1].Query
		} else {
			data[i].Soup = data[i-1].Soup
		}
	}
	r := Train(data)
	if r.Train*r.Validation != 0 || r.Ready {
		t.Fatalf("leaking groups %+v", r)
	}
}
func TestUnlearnableLabelsBlocked(t *testing.T) {
	data := examples(180)
	for i := range data {
		data[i].Title = "其他故事"
		data[i].Surface = ""
	}
	if Train(data).Ready {
		t.Fatal("indistinguishable classes")
	}
}
