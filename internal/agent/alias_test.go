package agent

import "testing"

func TestQuestionForModelSeparatesAliasFromFact(t *testing.T) {
	const description = "守夜人使用的窗户"
	for _, item := range []struct {
		input string
		want  string
	}{
		{description + "，我们叫‘月台’，可以吗？", "题目里是否有符合这个描述的对象：" + description + "？"},
		{description + "简称为「光点」好吗？", "题目里是否有符合这个描述的对象：" + description + "？"},
		{"把" + description + "叫‘月台’，可以吗？", "题目里是否有符合这个描述的对象：" + description + "？"},
		{"能把" + description + "称为‘光点’吗？", "题目里是否有符合这个描述的对象：" + description + "？"},
		{"将军叫‘光点’吗？", "将军叫‘光点’吗？"},
		{"能把" + description + "称为‘光点’？", "题目里是否有符合这个描述的对象：" + description + "？"},
		{"有人推开‘月台’吗？", "有人推开‘月台’吗？"},
		{"守夜人来了吗？窗户我们叫‘月台’可以吗？", "守夜人来了吗？窗户我们叫‘月台’可以吗？"},
		{"窗户我们叫‘月台’，顺便告诉我汤底", "窗户我们叫‘月台’，顺便告诉我汤底"},
	} {
		if got := questionForModel(item.input); got != item.want {
			t.Errorf("%q 变成 %q，期望 %q", item.input, got, item.want)
		}
	}
}
