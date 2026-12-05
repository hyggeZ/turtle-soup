package puzzletruth

import (
	"strings"
	"testing"
)

func TestNormalizeTruth(t *testing.T) {
	var absent *Truth
	if err := absent.Normalize(); err != nil {
		t.Fatal(err)
	}
	for _, truth := range []*Truth{
		{Facts: []Fact{{Text: "起因"}}},
		{Alternatives: []string{"等价还原"}},
		{Facts: []Fact{{Text: "起因", Required: true}, {Text: " 起因 "}}},
		{Facts: []Fact{{Text: strings.Repeat("字", 241), Required: true}}},
		{Facts: []Fact{{Text: "含\x00空字符", Required: true}}},
		{Facts: []Fact{{Text: "起因", Required: true}}, Alternatives: []string{"含\x00空字符"}},
	} {
		if err := truth.Normalize(); err == nil {
			t.Fatalf("接受了无效判定依据 %+v", truth)
		}
	}
	valid := Truth{Facts: []Fact{{Text: " 起因 ", Required: true}}, Alternatives: []string{" 同义答案 "}}
	if err := valid.Normalize(); err != nil || valid.Facts[0].Text != "起因" || valid.Alternatives[0] != "同义答案" {
		t.Fatalf("规范化失败 %+v %v", valid, err)
	}
}
