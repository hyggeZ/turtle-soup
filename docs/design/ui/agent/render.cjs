
const { chromium } = require('../../../../e2e/node_modules/playwright')
const { pathToFileURL } = require('node:url')
const path = require('node:path')

async function render() {
  const browser = await chromium.launch({channel:'msedge',headless:true})
  try {
    const page = await browser.newPage()
    const failures = []
    page.on('pageerror',err=>failures.push(err.message))
    page.on('requestfailed',req=>failures.push(req.url()))
    const gallery = pathToFileURL(path.join(__dirname,'gallery.html')).href
    await page.goto(gallery)
      failures.length = 0 // 首次导出时可能尚无预览图。
    const scenes = await page.locator('a[data-view]').evaluateAll(cards=>cards.map(el=>({
      src:el.getAttribute('href'), view:el.dataset.view, phone:el.hasAttribute('data-mobile')
    })))
    if (!scenes.length) throw Error('未找到静态页面')
    for (const {src,view,phone} of scenes) {
      const width = phone?412:1440
      await page.setViewportSize({width,height:phone?820:960})
      await page.goto(new URL(`index.html?view=${view}`,gallery).href)
      const size = await page.evaluate(async ()=>{
        await document.fonts.ready
        const clipped = [...document.querySelectorAll('main,section,aside,a,.ev,.question,.r,.settings,.skills')].filter(
          el=>el.scrollWidth>el.clientWidth+1
        ).map(el=>el.className)
        return {width:document.documentElement.scrollWidth,height:document.documentElement.scrollHeight,clipped}
      })
      console.log(src,size)
      if (size.width>width || size.clipped.length) failures.push(src+' 内容溢出')
      await page.screenshot({path:path.join(__dirname,src),fullPage:true})
    }
    if(failures.length) throw Error(failures.join('\n'))
    await page.setViewportSize({width:1472,height:900})
    await page.goto(gallery)
    await page.locator('img').evaluateAll(images=>Promise.all(images.map(img=>img.decode())))
    await page.screenshot({path:path.join(__dirname,'overview.png'),fullPage:true})
  } finally {
    await browser.close()
  }
}
render().catch(err=>{ console.error(err.message);process.exitCode=1 })
