// 账号管理页：列表渲染 + 创建表单 + 禁用操作。
const {test}=require('node:test');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const {chromium}=require('playwright');
const webRoot=path.join(__dirname,'web');

test('accounts page lists accounts and creates one',async()=>{
 const browser=await chromium.launch({headless:true,executablePath:process.env.RF4_TEST_BROWSER});
 try{
  const context=await browser.newContext({viewport:{width:1280,height:900}});
  await context.addInitScript(()=>localStorage.setItem('rf4_admin_token','fixture'));
  const page=await context.newPage(),errors=[];
  page.on('pageerror',e=>errors.push(e.message));
  let accounts=[{id:1,userid:1000001,username:'alice',status:'active',createdTs:1764000000}];
  await page.route('**/*',route=>{
   const url=new URL(route.request().url());
   if(url.pathname==='/')return route.fulfill({contentType:'text/html; charset=utf-8',body:fs.readFileSync(path.join(webRoot,'index.html'),'utf8')});
   if(url.pathname.startsWith('/app/')){
    const file=path.join(webRoot,url.pathname.replace(/^\//,''));
    if(fs.existsSync(file))return route.fulfill({contentType:file.endsWith('.css')?'text/css; charset=utf-8':'text/javascript; charset=utf-8',body:fs.readFileSync(file)});
    return route.fulfill({status:404,body:''});
   }
   if(url.pathname==='/api/me')return route.fulfill({contentType:'application/json',body:JSON.stringify({username:'admin'})});
   if(url.pathname==='/api/dashboard')return route.fulfill({contentType:'application/json',body:JSON.stringify({sessions:0,players:0,items:0,audits:0})});
   if(url.pathname==='/api/accounts'&&route.request().method()==='GET')
    return route.fulfill({contentType:'application/json',body:JSON.stringify({accounts})});
   if(url.pathname==='/api/accounts'&&route.request().method()==='POST'){
    const body=JSON.parse(route.request().postData());
    accounts=[...accounts,{id:2,userid:1000002,username:body.username,status:'active',createdTs:1764000000}];
    return route.fulfill({contentType:'application/json',body:JSON.stringify({ok:true,id:2,userid:1000002})});
   }
   if(url.pathname==='/api/accounts/status')return route.fulfill({contentType:'application/json',body:'{"ok":true}'});
   return route.fulfill({contentType:'application/json',body:'{}'});
  });
  await page.goto('http://127.0.0.1:19214/#accounts');
  await page.getByRole('heading',{name:'账号管理',exact:true}).waitFor();
  await page.getByText('alice', {exact:true}).waitFor();
  assert.equal(await page.getByText('1000001').count(),1);
  // 创建账号
  await page.locator('input[placeholder*="用户名"]').fill('bob');
  await page.locator('input[placeholder*="初始密码"]').fill('password123');
  await page.getByRole('button',{name:'创建账号'}).click();
  await page.getByText('bob',{exact:true}).waitFor();
  assert.deepEqual(errors,[]);
  await context.close();
 }finally{await browser.close()}
});
