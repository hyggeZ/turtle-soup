package main

import "turtle-soup/internal/creator"

type queryCase struct {
	id, query string
	expected  []int64
}

// These original excerpts and judgments are frozen before comparing rankers.
var referenceCorpus = evalCatalog{
	{ID: 1, Title: "钟表店", Surface: "钟表每到正午都停止走动。店员却从不修理。"},
	{ID: 2, Title: "错过的列车", Surface: "女孩来到空荡荡的车站，却转身离开。"},
	{ID: 3, Title: "被锁的门", Surface: "门从里面锁着，窗户也没有打开。"},
	{ID: 4, Title: "考试结束", Surface: "教室的计时器突然停止工作，考生继续写卷。"},
	{ID: 5, Title: "相框上的人", Surface: "他认出了照片里的人，却把名字说错。"},
	{ID: 6, Title: "最后一分钟", Surface: "停电后，抽签机重启，屏幕倒计时归零。"},
	{ID: 7, Title: "两把伞", Surface: "大雨里，保安收起陌生人留下的伞。失主却只问那把干伞去了哪里。"},
	{ID: 8, Title: "无声的音乐会", Surface: "演奏开始时琴弦没有响，观众却在同一小节鼓掌。"},
	{ID: 9, Title: "错送的蛋糕", Surface: "外卖员把生日蛋糕送错了房号，订蛋糕的人却给了五星好评。"},
	{ID: 10, Title: "被调换的姓名牌", Surface: "会议一开始她就发现胸前写的是同事的名字，但她并没有上错台。"},
	{ID: 11, Title: "没有收信人的信", Surface: "邮差把一封信投进了没有姓名的信箱。门后立刻传来感谢声。"},
	{ID: 12, Title: "潮水退去后", Surface: "海滩上的足迹消失了，搜寻者却因此知道应该去哪里。"},
	{ID: 13, Title: "会动的影子", Surface: "屋里只有一盏灯，墙边的影子却朝两个方向同时移动。"},
	{ID: 14, Title: "假钥匙", Surface: "旅客打开行李箱时，发现里面的钥匙不能开任何一把锁。"},
	{ID: 15, Title: "空电梯", Surface: "电梯没有载人却在每一层停下。最后一个住户主动按了报警键。"},
	{ID: 16, Title: "倒放的录像", Surface: "屏幕拍下玻璃碎裂的画面。店员倒放录像，才发现打碎的并不是原来那扇窗。"},
	{ID: 17, Title: "门外的花束", Surface: "花束每周摆在空屋门口，房主回来却说它从未送错。"},
	{ID: 18, Title: "图书馆的空位", Surface: "只剩一个座位，读者却从来不坐。馆员在闭馆前收走了椅子。"},
}

var referenceQueries = []queryCase{
	{"clock", "钟表 正午", []int64{1}},
	{"stopped-timer", "计时装置突然停下", []int64{1, 4}},
	{"station", "空车站 列车", []int64{2}},
	{"locked-room", "无法从外面进入的房间", []int64{3}},
	{"identification", "认错照片里的身份", []int64{5}},
	{"power-reset", "断电让读秒重新开始", []int64{6}},
	{"low-rain", "雨天有人捡到别人的雨具", []int64{7}},
	{"soundless", "没声音却知道应该拍手", []int64{8}},
	{"delivery-address", "送错门牌号的生日甜点", []int64{9}},
	{"badge", "名牌显示成了另一位员工", []int64{10}},
	{"letters", "没有署名的邮筒收到邮件", []int64{11}},
	{"tracks", "海浪抹去走路痕迹", []int64{12}},
	{"light", "单光源产生两个反向移动的投影", []int64{13}},
	{"decoy-key", "一把根本不能解锁的钥匙", []int64{14}},
	{"lift", "轿厢是空的仍然层层停靠", []int64{15}},
	{"video", "回放安防视频发现窗户不同", []int64{16}},
	{"flowers", "定期给没住人的房子送鲜花", []int64{17}},
	{"reading", "大家都避开唯一的空椅子", []int64{18}},
	{"address-oddities", "东西送至无人认领的地址仍被认为无误", []int64{9, 11, 17}},
	{"time-halt", "时间显示失灵 归零 停摆 计时", []int64{1, 4, 6}},
	{"name-mismatch", "名字和实际人物对不上", []int64{5, 10}},
	{"non-match", "火星探测器采集土壤", []int64{}},
}

var _ creator.Catalog = referenceCorpus
