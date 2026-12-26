package main

// Written after diagnosing the two false positives in the audit set.
// The floor is chosen before executing these new queries.
var transferCorpus = evalCatalog{
	{ID: 401, Title: "地面上的盐", Surface: "饭店每天开门前都在地板上撒盐。今天盐一粒没少，老板却直接关了门。"},
	{ID: 402, Title: "蓝色粉笔", Surface: "老师把黑板上最后一个字换成蓝色。全班同学立即蹲到课桌下面。"},
	{ID: 403, Title: "夜班面包师", Surface: "凌晨的面包店只卖昨天剩下的面包。买主捏了一下就知道山顶有没有下雪。"},
	{ID: 404, Title: "半条围巾", Surface: "姐姐每年寄回半条围巾。今年弟弟收到完整的一条，立刻请假买了机票。"},
	{ID: 405, Title: "慢下来的扶梯", Surface: "商场扶梯突然减速，站在最上面的小男孩松了口气。他等的人已经走了。"},
	{ID: 406, Title: "向下的箭头", Surface: "施工队把楼梯口所有安全出口的箭头都指向地面。第二天再也没有人走错路。"},
	{ID: 407, Title: "海报上的句号", Surface: "电影院售票员在海报上画了个句号，排队的客人纷纷掏出旧照片。"},
	{ID: 408, Title: "枕头下的明信片", Surface: "他从不出门，却每天从枕头下取出一张盖着新邮戳的明信片。"},
	{ID: 409, Title: "第二把伞", Surface: "天文台工作人员在晴朗的夜里打开两把伞，直到月亮消失才收起第一把。"},
	{ID: 410, Title: "小提琴盒", Surface: "乐手把空琴盒放在路中央。骑车的人看了一眼，纷纷下车推行。"},
	{ID: 411, Title: "旅馆的拖鞋", Surface: "清洁工只要数一数门口的拖鞋，就知道哪一间客房的电视坏了。"},
	{ID: 412, Title: "花店的温度", Surface: "柜台上的温度计忽然指向零度，花店老板马上拆下墙上的日历。"},
}
var transferQueries = []queryCase{
	{"salt", "地上的食盐没有被动过，店家反倒停止营业", []int64{401}},
	{"chalk", "教室里的蓝色文字让孩子们躲进桌子下面", []int64{402}},
	{"baker", "用过夜面包判断高山是否落雪", []int64{403}},
	{"scarf", "收到不再残缺的围巾马上订飞机票", []int64{404}},
	{"stairs", "自动扶梯变慢让等人的孩子感觉安心", []int64{405}},
	{"arrows", "出口标志朝下修改以后无人迷路", []int64{406}},
	{"posters", "影城宣传画上的小圆点让人拿出老相片", []int64{407}},
	{"postcard", "每天醒来枕头底下有刚寄出的邮政卡片", []int64{408}},
	{"stars", "为月亮的消失在观测站撑两把雨伞", []int64{409}},
	{"case", "自行车经过空的乐器盒时要下车", []int64{410}},
	{"slippers", "从客人鞋子的数量推断电视机故障", []int64{411}},
	{"calendar", "气温读数变化让卖花的人摘掉挂历", []int64{412}},
	{"empty-salt", "商店的食盐超过了保质期", nil},
	{"empty-chalk", "美术老师用粉笔给整张海报上色", nil},
	{"empty-baker", "烤面包时温度计坏了导致面包焦黑", nil},
	{"empty-scarf", "围巾落在飞机上，旅客向机组求助", nil},
	{"empty-stairs", "扶梯卡住了客人的鞋带", nil},
	{"empty-arrows", "露营者跟着地面上的箭头找到了山顶", nil},
	{"empty-posters", "电影海报上的演员没有出席首映礼", nil},
	{"empty-postcard", "明信片没有贴邮票被退回", nil},
	{"empty-stars", "天文台的观测镜头被大雨打湿", nil},
	{"empty-case", "小提琴手忘记带乐谱只好即兴演出", nil},
	{"empty-slippers", "酒店客房的热水器冻坏了", nil},
	{"empty-calendar", "学校发的日历缺少了闰年的一天", nil},
}
