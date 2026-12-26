package learning

import (
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
)

type Example struct {
	Owner                 int64
	Soup                  int64
	Query, Title, Surface string
	Helpful               bool
}

type Report struct {
	Trained       bool    `json:"trained"`
	Unique        int     `json:"unique"`
	Conflicts     int     `json:"conflicts"`
	Authors       int     `json:"authors"`
	Train         int     `json:"train"`
	Validation    int     `json:"validation"`
	Positive      int     `json:"positive"`
	Negative      int     `json:"negative"`
	Kept          int     `json:"kept"`
	FalsePositive int     `json:"falsePositive"`
	Reason        string  `json:"reason"`
	Ready         bool    `json:"ready"`
	Weights       Weights `json:"weights"`
}

// Group identical query/document votes. The split is made on connected
// components of queries and stories to prevent two kinds of label leakage.
func split(examples []Example, report *Report) (train, validation []pair) {
	type key struct {
		query string
		soup  int64
	}
	unique := map[key]Example{}
	conflicts := map[key]bool{}
	for _, e := range examples {
		k := key{normalize(e.Query), e.Soup}
		if k.query == "" {
			continue
		}
		if prev, ok := unique[k]; ok && prev.Helpful != e.Helpful {
			conflicts[k] = true
		}
		unique[k] = e
	}
	report.Conflicts = len(conflicts)
	var keys []key
	parents := map[string]string{}
	root := func(s string) string {
		for parents[s] != "" {
			s = parents[s]
		}
		return s
	}
	doc := func(k key) string { return fmt.Sprintf("s:%d", k.soup) }
	for k := range unique {
		if conflicts[k] {
			continue
		}
		keys = append(keys, k)
		a, b := root("q:"+k.query), root(doc(k))
		if a != b {
			parents[max(a, b)] = min(a, b)
		}
	}
	slices.SortFunc(keys, func(a, b key) int {
		if a.soup < b.soup {
			return -1
		}
		if a.soup > b.soup {
			return 1
		}
		return strings.Compare(a.query, b.query)
	})
	owners := map[int64]bool{}
	for _, k := range keys {
		e := unique[k]
		owners[e.Owner] = true
		h := fnv.New32a()
		_, _ = h.Write([]byte(root(doc(k))))
		p := pair{Extract(e.Query, e.Title, e.Surface), e.Helpful}
		if h.Sum32()%4 == 0 {
			validation = append(validation, p)
		} else {
			train = append(train, p)
		}
	}
	report.Authors, report.Unique = len(owners), len(keys)
	report.Train, report.Validation = len(train), len(validation)
	return
}

func Train(examples []Example) Report {
	var r Report
	train, test := split(examples, &r)
	positives := 0
	for _, p := range train {
		if p.y {
			positives++
		}
	}
	for _, p := range test {
		if p.y {
			r.Positive++
		} else {
			r.Negative++
		}
	}
	switch {
	case r.Authors < 3:
		r.Reason = "至少需要 3 位作者的独立样本"
	case positives < 8 || len(train)-positives < 8:
		r.Reason = "训练集的正例、负例各需至少 8 条"
	case r.Positive < 4 || r.Negative < 4:
		r.Reason = "独立验证集的正例、负例各需至少 4 条"
	default:
		r.Trained = true
		r.Weights = fit(train)
		for _, p := range test {
			if r.Weights.Score(p.x) < 0.5 {
				continue
			}
			if p.y {
				r.Kept++
			} else {
				r.FalsePositive++
			}
		}
		switch {
		case r.Kept != r.Positive:
			r.Reason = "验证集出现正例丢失"
		case r.FalsePositive >= r.Negative:
			r.Reason = "验证集负例误收没有减少"
		default:
			r.Ready = true
		}
	}
	return r
}
