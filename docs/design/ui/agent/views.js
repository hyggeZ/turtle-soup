
// 静态稿只使用本文件内的排版样例。路径参数只用于选择预定义页面。
const icons = {
  left: 'M20 12H4m7-7-7 7 7 7', right:'M4 12h16m-7-7 7 7-7 7',
  down:'m6 9 6 6 6-6', next:'m9 6 6 6-6 6', up:'M12 20V4m-7 7 7-7 7 7',
  external:'M5 19 19 5M6 5h13v13', close:'M5 5l14 14M19 5 5 19',
  check:'m4 12 5 5L20 6', copy:'M9 9h12v12H9zM5 15H3V3h12v2',
  done:'M21 12a9 9 0 1 1-4-7.5M8 12l3 3 10-10',
  eye:'M2 12s3.4-7 10-7 10 7 10 7-3.4 7-10 7S2 12 2 12Zm13 0a3 3 0 1 1-6 0 3 3 0 0 1 6 0',
  lock:'M5 10h14v11H5zM8 10V7a4 4 0 0 1 8 0v3m-4 4v3',
  pen:'m4 16 13-13 4 4-13 13-5 1zM14 6l4 4',
  idea:'M9 21h6M9 17c0-4-4-4-4-9a7 7 0 0 1 14 0c0 5-4 5-4 9ZM12 17v-6m-2-2 2 2 2-2',
  magic:'M10 4Q10 13 2 13Q10 13 10 22Q10 13 18 13Q10 13 10 4ZM19 2v6m-3-3h6',
  lamp:'M12 3v18M5 21h14M3 5h18l-4 5H7z',
  search:'M17 10A7 7 0 1 1 3 10a7 7 0 1 1 14 0ZM15 15l6 6',
  pause:'M8 6v12M16 6v12', play:'M6 4v16l13-8z',
  note:'M5 3h14v18H5zM9 8h6M9 12h6M9 16h3',
  book:'M3 5q5-2 9 1 4-3 9-1v15q-5-2-9 1-4-3-9-1zM12 6v15',
  warn:'M12 3 2 21h20L12 3ZM12 10v4m0 3v.3',
  clock:'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM12 7v5l4 2',
  history:'M3 4v6h6M3 10a9 9 0 1 1 1 7M12 7v5l3 2',
  retry:'M3 4v6h6m6 4h6v6M3 10a9 9 0 0 1 16.5-3M21 14a9 9 0 0 1-16 4',
  tool:'M14 3a6 6 0 0 0-6 8L2 17l5 5 6-6a6 6 0 0 0 8-7l-4 4-5-5 5-5z',
  model:'m12 2 9 5v10l-9 5-9-5V7zM3 7l9 5 9-5m-9 5v10',
  shield:'M12 2 3 6v5q0 7 9 11 9-4 9-11V6zM8 12l3 3 5-6',
  layers:'m12 3 10 5-10 5L2 8zM2 12l10 5 10-5M2 16l10 5 10-5',
  bars:'M4 5h9M9 12h9m-5 7h8', user:'M16 7a4 4 0 1 1-8 0 4 4 0 1 1 8 0ZM4 21a8 7 0 1 1 16 0',
  bubble:'M21 11a9 8 0 1 1-17 4L2 21l6-2a9 8 0 0 1 13-8ZM8 10h8m-8 4h4',
  flag:'M5 22V4c6-3 8 3 15 0v11c-7 3-9-3-15 0',
  plus:'M12 5v14M5 12h14', minus:'M5 12h14'
}
const i = (key,w=18) => `<svg aria-hidden="true" width="${w}" height="${w}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="${icons[key]}"/></svg>`
const link = (label,cls='',dest='') => `<a class="${cls}" ${dest?'href="'+(dest==='gallery'?'gallery.html':'?view='+dest)+'"':''}>${label}</a>`
const pill = (text,tone='') => `<span class="tag ${tone}">${text}</span>`
const note = (text,key='shield') => `<small class="note">${i(key,16)}${text}</small>`
const pageHead = (title,back,to,actions) => `<header>
  ${link(i('left',17)+`<span>${back}</span>`,'back',to)}
  <h1>${title}</h1><div class="actions">${actions}</div></header>`
const sub = (icon,title,extra='') => `<div class="sub">${i(icon,21)}<h3>${title}</h3>${extra}</div>`
const surface = '雨早就停了。每当一班列车靠站，她就撑开红伞。最后一班车开走后，她收起了伞，牵着一个人离开了。'
const answer = '她来接父亲。父亲视力很差，隔着车窗认不出女儿，却能分辨鲜红的伞。两人约好用红伞接站，所以她在每趟车进站时都撑起伞，直到父亲下车。'
const addition = '父亲临时改签，她不知道他会乘哪班车。'
const advice = '既然是接站，她为什么不知道父亲坐哪一班车？'
const smart = '补上改签的原因，就能解释她反复撑伞的动作，也不会提前揭开红伞的用途。'
const manuscript = () => `<section class="paper manuscript">
  <div class="cover"><div class="case">MYSTERY &nbsp;/&nbsp; 017</div>
  <h2>雨停以后 ${i('pen',21)}</h2></div>
  <div class="settings">${['类型 <b>本格</b>','难度 <b>中等</b>','恐怖程度 <b>无</b>'].map(x=>`<span>${x}${i('down',14)}</span>`).join('')}</div>
  <div class="writing">
    ${sub('eye','汤面','<small>玩家可见</small>')}
    <div class="lines">${surface.replace("每当一班列车靠站","<mark>每当一班列车靠站</mark>")}</div>
    ${sub('lock','汤底','<small>含谜底</small>')}
    <div class="lines">${answer}</div>
    <div class="spacer"></div>
    ${sub('idea','分级提示','<small>已填写 2 条</small><span class="spacer"></span>'+i('down'))}
  </div></section>`
const assistant = () => `<aside class="paper assistant">
  <div class="tabs">${link(i('magic',21)+'创作助手','on','studio')}${link(i('play',18)+'AI 试玩','','report')}</div>
  <div class="sidebody">
    <div class="skills">${['构思新题','审查草稿','设计提示','查找参考'].map((s,n)=>link(s,n===1?'on':'',['compose','studio','hints','search'][n])).join('')}</div>
    <div class="inquiry">检查一下，有没有解释不通的地方？</div>
    <div class="byline">${i('magic',20)} 审查结果 <small>任务 #1284</small></div>
    <h2>还缺一条时间线索</h2>
    <p>${advice}</p>
    <div class="proposal"><strong>${i('pen',16)}建议补入汤底</strong><p>${addition}</p>
    ${link('查看修改对比'+i('right',16),'text','compare')}</div>
    <p class="explain">${smart}</p>
    <div class="spacer"></div>
    <div class="ask">继续提问，或换个角度检查草稿…<footer>${note('当前草稿','note')}${link(i('up',21),'send')}</footer></div>
  </div></aside>`
const studio = () => pageHead('创作工作台','返回首页','gallery',
  '<small class="unpub">'+i('pen',15)+' 草稿</small>'+link(i('eye')+'预览','outline')+link('发布题目'+i('external',17),'primary'))+
  `<div class="grid">${manuscript()}${assistant()}</div>`
const compare = () => studio()+`<div class="dim"><section class="paper modal">
  <div class="row"><div class="over">REVIEW &nbsp; / &nbsp; 1284</div>${link(i('close',23),'','studio')}</div>
  <h2>把这条线索补进汤底？</h2>
  <p>标题和汤面保持原样。确认后仍可编辑，题目不会自动发布。</p>
  <div class="diff">${sub('lock','汤底',pill('新增 1 句'))}
    <p>她来接父亲。父亲视力很差，隔着车窗认不出女儿，却能分辨鲜红的伞。</p>
    <div class="added">${i('plus',17)}${addition}</div>
    <p>两人约好用红伞接站，所以她在每趟车进站时都撑起伞，直到父亲下车。</p></div>
  <footer>${link('继续修改','secondary','studio')}${link(i('check')+'填入编辑器','primary','report')}</footer>
</section></div>`

const refs = [
  ['046','末班电车','电车每次经过那栋公寓，司机都会短暂熄灭车厢里的灯。今天灯一直亮着，站台上的人却鼓起了掌。'],
  ['112','窗前的灯','每天晚上九点，老人都要把灯打开再关上。对面那扇窗终于亮起来时，他却搬走了。'],
  ['203','钟声响过三次','钟表匠每天都把店里的钟调慢五分钟。直到有位客人提早进了门，他才把钟拨回去。']
]
const search = () => pageHead('查找参考','创作工作台','studio',note('仅检索公开汤面'))+`
  <div class="grid">
    <section class="paper padded results">
      <div class="over">PUBLIC ARCHIVE</div>
      <h2>在题库里找灵感</h2>
      <div class="searchbox">${i('search',21)} 车站、约定的信号、重复动作 ${link('检索','solid')}</div>
      ${note('检索只用上方关键词，不附带草稿。','lock')}
      <div class="row"><b>引用的公开题面</b><small>共 3 条</small></div>
      ${refs.map(([id,t,s],n)=>`<article class="result ${n===0?'chosen':''}">
        <div class="thumb t${n}"></div>
        <div><h3>${t} <small>#${id}</small></h3><p>${s}</p></div>${i('next')}
      </article>`).join('')}
    </section>
    <aside class="paper reading">
      <div class="photo"></div>
      <div class="padded">
        <div class="byline">${i('magic',21)} 创作助手 <small>任务 #1282</small></div>
        <h2>让重复动作成为线索</h2>
        <p>《末班电车》先用“每次”建立规律，再用“今天”打破它。读者会自然地问，今天发生了什么？</p>
        <p>《窗前的灯》把两个地点连在一起，读者需要猜出谁在看、谁在回应。</p>
        <div class="idea">${sub('idea','换个写法')}<p>试试保留动作，让观察者换个位置。从车窗里看出去，站台上什么最显眼？</p></div>
        <div class="spacer"></div>
        ${link(i('left')+'回到草稿','secondary','studio')}
      </div>
    </aside>
  </div>`
const steps = ['生成盲测计划','主持答复 · 问题一','主持答复 · 问题二','主持答复 · 问题三','校验还原','生成质检报告']
const times = ['2.16','0.84','1.05','0.91','1.34','2.42']
const questions = [
  ['她撑伞是为了避免被雨淋湿吗？','否'],
  ['她希望列车上的某个人看见伞吗？','是'],
  ['如果伞换成别的颜色，会影响接人吗？','是']
]
const progress = n => `<div class="progress">${steps.map((_,j)=>`<s class="${j<n?'filled':''}"></s>`).join('')}</div>`
const timeline = (n) => `<ol class="timeline">${steps.map((s,j)=>`<li class="${j<n?'ready':j===n?'err':''}">
  <u>${j<n?i('check',14):j===n?'!':j+1}</u>${s}<span>${j<n?times[j]+' s':j===n?'超时':'等待中'}</span>
  </li>`).join('')}</ol>`
const report = (paused=false) => pageHead('AI 试玩','创作工作台','studio',
  link(i('history')+'试玩记录'+i('down',14),'outline',paused?'report':'paused')+link(i('play',16)+'新建试玩','primary'))+`
  <div class="grid test">
    <section class="paper record">
      <div class="cover">
        <div class="case">PLAYTEST &nbsp;/&nbsp; #376</div>
        <h2>雨停以后</h2>
        ${pill(paused?'需要重试':'等待作者验收',paused?'red':'gold')}
      </div>
      <div class="padded">
        ${sub('bubble','盲试玩问答')}
        <p class="intro">模拟玩家只看标题和汤面，一次提出三个问题和一个猜测。</p>
        ${questions.map(([s,v],j)=>`<div class="question"><em>0${j+1}</em>${s}${pill(v,v==='是'?'':'red')}</div>`).join('')}
        <div class="guess">
          ${sub('user','玩家的初始猜测',paused?pill('待校验','muted'):pill('还原不完整','gold'))}
          <p>她在等一位从没见过面的网友。两人说好用红伞作为见面的暗号，这样对方在车上就能找到她。</p>
        </div>
        <div class="spacer"></div>
        ${note('提问和猜测均在主持答复前生成。','eye')}
      </div>
    </section>
    <aside class="paper check">
      <div class="row">${sub('layers','执行进度')}<small>已保存 <b>${paused?4:6} / 6</b> 步</small></div>
      ${progress(paused?4:6)}
      ${timeline(paused?4:6)}
      ${paused?`<div class="notice">${sub('warn','校验还原时超时')}<p>前三次答复已经保存。继续时从第 5 步重试，无需重新生成问题。</p>
          <small>手动恢复次数剩余 2 次</small></div>
          <div class="spacer"></div><footer>${link('取消试玩','secondary')}${link(i('retry')+'继续未完成步骤','primary','report')}</footer>`:
        `<div class="idea">${sub('flag','质检发现 1 处歧义')}<p>“接从没见过面的网友”也能解释红伞。汤面还缺一条暗示两人早已相识的线索。</p>
        <b>建议</b><p>在结尾加上“那个人像往常一样，把手搭在她肩上”。</p></div>
        <div class="spacer"></div><footer>${link('返回修改','secondary','studio')}${link(i('check')+'确认已查看','primary')}</footer>`}
    </aside>
  </div>`

// 时间与用量是排版样本。总量和瀑布图位置均由同一份样本计算。
const events = [
  ['模型','qwen3.8-flash-next',990,721,72],
  ['工具','read_draft',6,0,0],
  ['模型','qwen3.8-flash-next',1170,1164,86],
  ['工具','review_draft',1530,0,0],
  ['模型','qwen3.8-flash-next',1194,1402,291]
]
const sum = k => events.reduce((a,row)=>a+row[k],0)
const count = n => n.toLocaleString('en-US')
const ms = sum(2)
const total = count(sum(3)+sum(4))
const samples = [
  ['1285','设计提示','运行中','21:16:36','—','—'],
  ['1284','审查草稿','已完成','21:15:08',(ms/1000).toFixed(2),total],
  ['1283','构思新题','已完成','21:08:50','6.25','4,210'],
  ['1282','查找参考','已完成','20:59:36','3.24','1,652'],
  ['1281','设计提示','失败','20:53:21','8.00','925'],
  ['1280','审查草稿','已完成','20:47:30','5.70','3,621'],
  ['1279','查找参考','已完成','20:38:19','2.58','1,775'],
  ['1278','构思新题','已完成','20:26:41','4.71','2,593']
]
const status = s => pill('<u></u>'+s,({'运行中':'blue','失败':'red','需要重试':'red','待验收':'gold','排队中':'muted'})[s]||'')
const metrics = data => `<section class="metrics">${data.map(([l,n,u,ico])=>
  `<div><span>${i(ico,17)}${l}</span><b>${n}</b> <small>${u}</small></div>`).join('')}</section>`
const dashboard = () => pageHead('Harness 控制台','管理后台','gallery',
  `<div class="lights"><u></u>创作助手已启用 <u></u>向量检索已配置</div>`+link(i('retry',16)+'刷新','outline'))+
  metrics([['最近任务',samples.length,'条','layers'],['已完成',6,'条','done'],['运行中',1,'条','clock'],['失败',1,'条','warn']])+
  `<div class="grid admin">
    <section class="paper runs">
      <div class="row">${sub('note','创作任务')} ${link('全部状态'+i('down',15),'secondary')}</div>
      <div class="rows">
        <div class="r labels"><span>编号</span><span>技能</span><span>状态</span><span>开始时间</span><span>用时</span><span>Token</span><span></span></div>
        ${samples.map(([id,skill,s,t,secs,toks])=>link(
          `<span>#${id}</span><b>${skill}</b><span>${status(s)}</span><span>${t}</span><span>${secs}${secs==='—'?'':' s'}</span><span>${toks}</span>${i('next',17)}`,
          'r'+(id==='1284'?' chosen':''),id==='1284'?'trace':'')).join('')}
      </div>
      <footer>${note('仅显示执行元数据，隐藏草稿、提示词和工具内容。')}</footer>
    </section>
    <aside class="paper jobs">
      <div class="row">${sub('play','试玩任务')}<small>最近 4 条</small></div>
      ${[['377','运行中',2,0],['376','待验收',6,1],['375','需要重试',4,0],['374','已完成',6,0]].map(([id,s,n,r])=>`<div class="job">
        <div class="row"><b>#${id}</b>${status(s)}</div>
        ${progress(n)}
        <div class="row"><small>已保存 ${n} / 6 步</small><small>恢复 ${r} 次</small></div></div>`).join('')}
      <div class="spacer"></div>${note('恢复和验收由作者操作。','user')}
    </aside>
  </div>`
const trace = () => pageHead('任务详情','Harness 控制台','dashboard',link(i('retry',16)+'刷新','outline'))+`
  <section class="paper details">
    <div class="row"><div><div class="over">CREATOR RUN &nbsp;/&nbsp; #1284</div>
      <div class="headline"><h2>审查草稿</h2>${status('已完成')}</div></div>
      <div class="req"><small>请求 ID</small> <code>7ab2cf15f0984d04</code> ${i('copy',15)}</div>
    </div>
    ${metrics([['总用时',(ms/1000).toFixed(2),'秒','clock'],['模型调用',3,'次','model'],['工具调用',2,'次','tool'],['模型用量',total,'Token','layers']])}
    <div class="row">${sub('bars','执行时间线')}<div class="legend"><u></u>模型 <u></u>工具</div></div>
    <div class="waterfall">
      <div class="ev labels"><span>执行步骤</span><div class="scale">${[0,1,2,3,4,5].map(n=>`<span>${n} s</span>`).join('')}</div><span>用时</span><span>Token</span></div>
      ${events.map(([kind,name,d,a,b],j)=>{
        const start=events.slice(0,j).reduce((s,e)=>s+e[2],0)
        const model=kind==='模型'
        return `<div class="ev ${model?'model':'tool'}">
          <div><em>0${j+1}</em>${i(model?'model':'tool',17)}<code>${name}</code></div>
          <div class="track"><span style="left:${start/50}%;width:${d/50}%"></span></div>
          <span>${count(d)} ms</span><span>${model?count(a+b):'—'}</span>
        </div>`}).join('')}
    </div>
    <footer>${note('只记录调用名称、状态、用时和模型用量。')}<div>输入 <b>${count(sum(3))}</b>　 输出 <b>${count(sum(4))}</b></div></footer>
  </section>`


const compose = () => pageHead('构思新题','创作工作台','studio',note('生成的题稿需要作者确认','pen'))+`
  <div class="grid start">
    <section class="paper brief padded">
      <div class="over">STORY BRIEF</div>
      <h2>从一个反常的动作开始</h2>
      ${sub('pen','创作要求')}
      <div class="prompt">我想写一个温暖的车站故事。雨已经停了，站台上还有人在反复撑伞。帮我想一个现实中说得通的原因。</div>
      ${sub('search','公开参考检索词','<small>选填</small>')}
      <div class="searchbox">车站、约定的信号</div>
      ${note('在公开题面中查找参考，不检索其他作者的汤底。','lock')}
      <div class="spacer"></div>
      <div class="thread">${sub('idea','构思方向')}<p>把伞当作远处也能认出的信号。雨停以后，撑伞才会格外显眼。</p></div>
      <div class="spacer"></div>
      ${link(i('retry')+'再构思一版','secondary')}
    </section>
    <section class="paper draft">
      <div class="cover"><div class="case">STORY PROPOSAL &nbsp;/&nbsp; #1283</div><h2>雨停以后</h2></div>
      <div class="padded">
        ${sub('eye','汤面') }
        <p>${surface}</p>
        ${sub('lock','汤底')}
        <p>${answer}</p>
        <div class="spacer"></div>
        <footer>${note('填入后可以继续修改。','pen')}${link('填入编辑器'+i('right'),'primary','studio')}</footer>
      </div>
    </section>
  </div>`
const tips=[
  ['方向','想一想，她为什么只在列车靠站时撑伞？'],
  ['追问','如果你坐在驶来的列车上，从车窗望出去，会先注意到什么？'],
  ['线索','要在站台上找到一个看不清脸的人，醒目的颜色也许比长相更有用。']
]
const hints = () => pageHead('设计提示','创作工作台','studio',link(i('play',15)+'AI 试玩','outline','report'))+`
  <div class="grid hints">
    <section class="paper padded">
      <div class="row">${sub('magic','分级提示建议')}<small>任务 #1285</small></div>
      <p class="intro">从提问方向到关键线索，逐级缩小推理范围。</p>
      ${tips.map(([t,s],j)=>`<div class="hint ${j===1?'focus':''}">
        <div class="row"><b><em>0${j+1}</em>${t}</b>${j===1?pill('预览中'):i('eye')}</div>
        <p>${s}</p></div>`).join('')}
      <div class="spacer"></div>
      <footer>${link(i('retry')+'重新生成','secondary')}${link('填入提示栏'+i('right'),'primary','studio')}</footer>
    </section>
    <aside class="paper trial">
      <div class="cover"><div class="case">PLAYER VIEW</div><h2>雨停以后</h2></div>
      <div class="padded">
        ${sub('eye','玩家视角') }<p>${surface}</p>
        <div class="idea">${sub('idea','第 2 条提示')}<p>${tips[1][1]}</p></div>
        <div class="spacer"></div>
        ${note('预览只显示汤面和当前提示。','lock')}
      </div>
    </aside>
  </div>`

const pages={studio,compose,hints,search,compare,paused:()=>report(true),report,dashboard,trace}
const view = new URLSearchParams(location.search).get('view')
const key = Object.hasOwn(pages,view)?view:'studio'
document.body.className=key
document.querySelector('main').innerHTML=pages[key]()
