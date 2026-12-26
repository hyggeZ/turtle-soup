package main

// Frozen before the first evaluation of the evidence policy. Positive queries
// paraphrase a causal anomaly; negatives share a setting but describe another event.
var challengeCorpus = evalCatalog{
	{ID: 201, Title: "不停的旋转门", Surface: "商场打烊后，旋转门每过一小时就自己转半圈。保安一直在记下每次转动的时间。"},
	{ID: 202, Title: "消失的签名", Surface: "领完奖品回家，他发现奖状上的名字不见了。把奖状放进冰箱，签名又出现了。"},
	{ID: 203, Title: "早到的明信片", Surface: "邮递员把明信片交给她。她看了邮戳，马上取消了第二天去寄信的计划。"},
	{ID: 204, Title: "空白的菜单", Surface: "客人翻开空白菜单，点了三道菜。服务员只摸了摸纸的边缘就记下了菜名。"},
	{ID: 205, Title: "倒穿的鞋", Surface: "雪停了。他把鞋子反着穿，在院子里走了一趟，邻居误以为他已经出门。"},
	{ID: 206, Title: "红色气球", Surface: "每次列车经过山谷，站长都会放飞一只红气球。今天没见到气球，司机立即停车。"},
	{ID: 207, Title: "关掉录音", Surface: "录音师听完一段无声的录音，立刻发现隔壁的钟被人换掉了。"},
	{ID: 208, Title: "失而复得", Surface: "他每天都去失物招领处找同一把伞。一天工作人员把伞交给他，他却报了警。"},
	{ID: 209, Title: "没点燃的蜡烛", Surface: "她向一排从未点燃的蜡烛吹了一口气，房间里的灯全灭了。"},
	{ID: 210, Title: "图书馆的归还日", Surface: "他把书提前一天还了。管理员看到夹在书里的借书卡，立即拨通了急救电话。"},
	{ID: 211, Title: "最后一块拼图", Surface: "拼图缺了一块。孩子透过缺口看了一眼，认出了十年前失踪的人。"},
	{ID: 212, Title: "沉默的裁判", Surface: "运动员冲过终点后，裁判始终没有吹哨。他却因此知道自己赢了比赛。"},
}

var challengeQueries = []queryCase{
	{"spinning", "闭店以后门按固定间隔自动旋转", []int64{201}},
	{"cold", "用低温让纸上消失的字迹重新显现", []int64{202}},
	{"post", "收到带邮戳的卡片后决定不寄信", []int64{203}},
	{"menu", "没有文字的菜单 靠触摸纸边点餐", []int64{204}},
	{"footprints", "把鞋穿反让雪地脚印误导旁人", []int64{205}},
	{"balloon", "火车司机没看到红气球信号就刹车", []int64{206}},
	{"silence", "从没有声音的音频发现时钟被调包", []int64{207}},
	{"umbrella", "找回遗失的雨具反而报警", []int64{208}},
	{"candle", "吹没着火的蜡烛使电灯熄灭", []int64{209}},
	{"library", "图书管理员看见归还书中的卡片后叫救护车", []int64{210}},
	{"puzzle", "透过拼图缺失的位置识别失踪者", []int64{211}},
	{"whistle", "选手听不到哨响却确定自己夺冠", []int64{212}},
	{"mall-shop", "顾客在购物中心买错了颜色相近的衣服", nil},
	{"cold-chain", "商家运输雪糕时冷藏箱坏了", nil},
	{"address", "快递员不认识地址向路人问路", nil},
	{"price", "餐厅打折导致菜品实际价格比价目表低", nil},
	{"shoelace", "鞋带打了死结解不开", nil},
	{"platform", "车站检票口丢了一张儿童票", nil},
	{"tape", "麦克风录进去的歌声走调", nil},
	{"weather", "出门时下雨却忘带雨衣", nil},
	{"birthday", "寿星买了一块没有奶油的生日蛋糕", nil},
	{"late", "借阅证超过有效期无法续借", nil},
	{"toy", "家长把积木装进玩具箱", nil},
	{"track", "运动场地突然积水导致比赛延期", nil},
}
