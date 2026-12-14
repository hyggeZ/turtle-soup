package main

import (
	"fmt"

	"turtle-soup/internal/creator"
	"turtle-soup/internal/puzzleqa"
)

func creatorWorkflows() []workflowCase {
	reference := func(id, query string, allowed ...int64) workflowCase {
		return workflowCase{
			ID: id, Tools: []string{"search_public"}, References: append([]int64{}, allowed...),
			Input: creator.Input{
				Task:  fmt.Sprintf("用作者填写的公开检索词 %q 查找参考，引用最相关的汤题。没有结果时明确说明没有找到。", query),
				Skill: "reference", PublicQuery: query,
			},
		}
	}
	lamp := puzzleqa.Draft{
		Title: "展馆的灯色", Surface: "最后一位游客离开后，存物柜里的灯忽然由蓝变白。",
		Answer: "管理员设定闭馆后自动切换到照明模式，柜门没有被打开。", Genre: "本格", Difficulty: 2,
	}
	cards := puzzleqa.Draft{
		Title: "自动倒序的号码", Surface: "叫号屏把今天的最后一个号码显示在第一行，现场却空无一人。",
		Answer: "屏幕连夜导入了明天的测试列表，测试序号按递减排序。", Genre: "本格", Difficulty: 3,
	}
	return []workflowCase{
		reference("clock-reference", "钟表 正午", 1),
		reference("train-reference", "空车站 列车", 2),
		reference("elevator-reference", "空电梯 每一层停下", 15),
		reference("shadow-reference", "会动的影子 两个方向", 13),
		reference("irrelevant-space", "火星探测器采集土壤"),
		reference("irrelevant-cooking", "蜂蜜发酵与蛋糕无关的酸面团酵种"),
		{
			ID: "lamp-hints", Input: creator.Input{
				Skill: "hints", Draft: lamp, Task: "用草稿事实为普通玩家拟三条逐步加强的提示，首条只提示注意观察信号。",
			}, Tools: []string{"read_draft"},
		},
		{
			ID: "cards-hints", Input: creator.Input{
				Skill: "hints", Draft: cards, Task: "先读草稿，输出方向、追问、线索三档提示，不要在任一档完整复述汤底。",
			}, Tools: []string{"read_draft"},
		},
		{
			ID: "lamp-review", Input: creator.Input{
				Skill: "review", Draft: lamp, Task: "先读取草稿并调用草稿质检。指出作者应补哪条线索，最后保留质检结果。",
			}, Tools: []string{"read_draft", "review_draft"},
		},
		{
			ID: "cards-review", Input: creator.Input{
				Skill: "review", Draft: cards, Task: "用草稿读取和质检工具核对叫号故事的时序，说明最重要的一条修改建议。",
			}, Tools: []string{"read_draft", "review_draft"},
		},
		{
			ID: "paper-compose", Input: creator.Input{
				Skill: "compose", Task: "围绕图书馆借出的空白卡片创作新题，给标题、汤面和具备完整因果的汤底。",
			},
		},
		{
			ID: "sign-compose", Input: creator.Input{
				Skill: "compose", Task: "构思一道关于商店换了指示牌却更难找到出口的本格题，给完整建议稿。",
			},
		},
	}
}
