// 主题持久化回归：切换主题 → 刷新 → 路由跳转，<html data-theme> 都要保持一致。
// 曾经只有总览页渲染 themeMenu() 时才应用主题，导致在别的路由刷新会丢主题。
const {test}=require('node:test');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const {chromium}=require('playwright');
const webRoot=path.join(__dirname,'web');

function launch(){return chromium.launch({headless:true,executablePath:process.env.RF4_TEST_BROWSER})}

// 直接喂磁盘上的真实页面与模块，只把 /api/* 换成空数据，保证测的是线上代码。
async function serveApp(page,opts={}){
 await page.route('**/*',async route=>{
  const url=new URL(route.request().url());
  if(url.pathname==='/')return route.fulfill({contentType:'text/html; charset=utf-8',body:fs.readFileSync(path.join(webRoot,'index.html'),'utf8')});
  if(url.pathname.startsWith('/app/')){
   const file=path.join(webRoot,url.pathname.replace(/^\//,''));
   if(!fs.existsSync(file))return route.fulfill({status:404,body:''});
   // 可选的模块加载延迟：用来证明主题在 app 模块启动之前就已经生效。
   if(opts.delayMain&&url.pathname==='/app/main.js')await new Promise(r=>setTimeout(r,400));
   return route.fulfill({contentType:file.endsWith('.css')?'text/css; charset=utf-8':'text/javascript; charset=utf-8',body:fs.readFileSync(file)});
  }
  if(url.pathname==='/api/me')return route.fulfill({contentType:'application/json',body:JSON.stringify({username:'admin'})});
  if(url.pathname==='/api/dashboard')return route.fulfill({contentType:'application/json',body:JSON.stringify({sessions:0,players:0,items:0,audits:0})});
  if(url.pathname==='/api/audit'||url.pathname==='/api/players')return route.fulfill({contentType:'application/json',body:'null'});
  return route.fulfill({contentType:'application/json',body:'{}'});
 });
}

const themeAttr=page=>page.evaluate(()=>document.documentElement.dataset.theme||'');
const themeStored=page=>page.evaluate(()=>localStorage.getItem('rf4.theme'));

test('theme choice survives reload on a non-dashboard route',async()=>{
 const browser=await launch();
 try{
  const context=await browser.newContext({viewport:{width:1280,height:900},reducedMotion:'reduce',colorScheme:'light'});
  await context.addInitScript(()=>localStorage.setItem('rf4_admin_token','fixture'));
  const page=await context.newPage(),errors=[];
  page.on('pageerror',e=>errors.push(e.message));
  await serveApp(page);

  // 在总览页切到深色。
  await page.goto('http://127.0.0.1:19214/#dashboard');
  await page.locator('#themeBtn').waitFor();
  await page.locator('#themeBtn').click();
  await page.getByRole('option',{name:'深色 · 墨黑'}).click();
  assert.equal(await themeAttr(page),'dark');
  assert.equal(await themeStored(page),'dark');

  // 路由跳转不丢。
  await page.getByRole('navigation',{name:'总类导航'}).getByRole('link',{name:/玩家管理/}).click();
  await page.getByRole('heading',{name:'玩家管理',exact:true}).waitFor();
  assert.equal(await themeAttr(page),'dark');

  // 关键回归：在非总览路由刷新，主题必须立刻还在。
  await page.reload();
  await page.getByRole('heading',{name:'玩家管理',exact:true}).waitFor();
  assert.equal(await themeAttr(page),'dark','刷新后 <html data-theme> 应保持 dark');
  assert.equal(await themeStored(page),'dark');

  // 回总览，控件文案与选中项应与存储一致。
  await page.getByRole('navigation',{name:'总类导航'}).getByRole('link',{name:/总览/}).click();
  await page.getByRole('heading',{name:'总览',exact:true}).waitFor();
  await page.locator('#themeBtn').waitFor();
  assert.equal((await page.locator('#themeNow').innerText()).trim(),'深色 · 墨黑');
  assert.equal(await page.locator('#themeMenu li[aria-selected="true"]').getAttribute('data-v'),'dark');

  // 切回「跟随系统」：系统浅色时写 light，刷新后依旧跟随系统。
  await page.locator('#themeBtn').click();
  await page.getByRole('option',{name:'跟随系统'}).click();
  assert.equal(await themeAttr(page),'light');
  assert.equal(await themeStored(page),'system');
  await page.reload();
  await page.getByRole('heading',{name:'总览',exact:true}).waitFor();
  assert.equal(await themeAttr(page),'light');
  assert.equal(await themeStored(page),'system');

  // 跟随系统期间，系统切到深色要实时同步，不能等用户重新选择主题。
  await page.emulateMedia({colorScheme:'dark'});
  await page.waitForFunction(()=>document.documentElement.dataset.theme==='dark');
  assert.equal(await themeStored(page),'system');
  assert.equal((await page.locator('#themeNow').innerText()).trim(),'跟随系统');

  // 手动主题必须优先于系统变化；只有「跟随系统」才响应 matchMedia。
  await page.locator('#themeBtn').click();
  await page.getByRole('option',{name:'浅色 · 骨白'}).click();
  assert.equal(await themeAttr(page),'light');
  await page.emulateMedia({colorScheme:'dark'});
  assert.equal(await themeAttr(page),'light');

  assert.deepEqual(errors,[]);
  await context.close();
 }finally{await browser.close()}
});

test('saved theme is applied before the app module boots',async()=>{
 const browser=await launch();
 try{
  const context=await browser.newContext({viewport:{width:1280,height:900},reducedMotion:'reduce'});
  await context.addInitScript(()=>localStorage.setItem('rf4_admin_token','fixture'));
  const page=await context.newPage();
  // 先正常加载一次并选好浅色，让存储里留下 light。
  await serveApp(page);
  await page.goto('http://127.0.0.1:19214/#dashboard');
  await page.locator('#themeBtn').waitFor();
  await page.locator('#themeBtn').click();
  await page.getByRole('option',{name:'浅色 · 骨白'}).click();
  assert.equal(await themeStored(page),'light');

  // 换一个页面对象，把 main.js 拖慢 400ms：此时 html 上的 data-theme 只能来自 <head> 内联脚本。
  const slow=await context.newPage();
  await serveApp(slow,{delayMain:true});
  await slow.goto('http://127.0.0.1:19214/#players',{waitUntil:'domcontentloaded'});
  assert.equal(await themeAttr(slow),'light','首屏渲染前就应恢复主题，避免刷新闪一下浅色/深色');
  await context.close();
 }finally{await browser.close()}
});

test('system dark theme is applied before the app module boots',async()=>{
 const browser=await launch();
 try{
  const context=await browser.newContext({viewport:{width:1280,height:900},reducedMotion:'reduce',colorScheme:'dark'});
  await context.addInitScript(()=>{
   localStorage.setItem('rf4.theme','system');
   localStorage.setItem('rf4_admin_token','fixture');
  });
  const page=await context.newPage();
  await serveApp(page,{delayMain:true});
  await page.goto('http://127.0.0.1:19214/#dashboard',{waitUntil:'domcontentloaded'});
  assert.equal(await themeAttr(page),'dark','system/dark 的首屏属性必须由 head 内联脚本写入');
  await context.close();
 }finally{await browser.close()}
});
