const {test}=require('node:test');
const assert=require('node:assert/strict');
const path=require('node:path');
const {chromium}=require('playwright');

test('portal session expiry and game membership display',async t=>{
  const browser=await chromium.launch({executablePath:process.env.RF4_TEST_BROWSER});t.after(()=>browser.close());
  const page=await browser.newPage();page.setDefaultTimeout(5000);
  const errors=[];page.on('pageerror',e=>errors.push(e.message));
  let expired=false,session=0,uid=42,specialName='',accountMode=false,premium=false;const origin='https://portal.fixture.test';
  await page.route('**/*',async route=>{
    const req=route.request(),u=new URL(req.url());if(u.origin!==origin)return route.abort();
    const key=u.pathname.replace('/portal/api/','');
    if(key===u.pathname){const file=path.basename(u.pathname.endsWith('/')?'index.html':u.pathname);if(!/^(index\.html|local\.(?:js|css)|harbor-dawn\.webp)$/.test(file))return route.fulfill({status:404});return route.fulfill({path:path.join(__dirname,'web',file)});}
    if(key==='session'&&req.method()==='GET')return route.fulfill({json:{accountRequired:accountMode}});
    if(key==='session'&&req.method()==='POST'){assert.equal(req.headers().authorization,undefined);expired=false;return route.fulfill({json:{token:'fixture-'+(++session)}});}
    if(key==='account/session'&&req.method()==='POST'){
      assert.deepEqual(req.postDataJSON(),{username:'fixture',password:'fixture-password'});
      expired=false;return route.fulfill({json:{token:'fixture-'+(++session)}});
    }
    assert.equal(req.headers().authorization,'Bearer fixture-'+session);
    if(expired)return route.fulfill({status:401,body:'expired'});
    if(key==='profile')return route.fulfill({json:{userId:uid,nickname:specialName||'玩家'+uid,username:'fixture',level:1,experience:1874200,goldMinor:100,silverMinor:1000,premium,premiumUntil:premium?Date.UTC(2030,0,1):null}});
    if(key==='session'&&req.method()==='DELETE')return route.fulfill({json:{ok:true}});
    throw Error('Unexpected request: '+req.method()+' '+key);
  });
  const login=async()=>{
    const enter=page.getByRole('button',{name:'进入个人中心',exact:true});await enter.focus();await page.keyboard.press('Enter');
    const submit=page.getByRole('button',{name:'登录',exact:true});await submit.click({trial:true});await submit.focus();await page.keyboard.press('Space');
    await page.getByRole('heading',{name:'玩家'+uid}).waitFor();
  };
  await page.goto(origin+'/portal/');await login();await page.getByRole('link',{name:'个人中心',exact:true}).click();
  await page.getByRole('heading',{name:'玩家42'}).waitFor();assert.equal(session,1);
  assert.equal(await page.locator('#account-premium').textContent(),'未开通');
  assert.equal(await page.locator('#local-member').count(),0);
  premium=true; // Membership state changed in the game store.
  await page.getByRole('button',{name:'刷新账户'}).click();
  await page.getByText('已开通',{exact:true}).waitFor();
  assert.notEqual(await page.locator('#profile-membership').textContent(),'未开通');
  expired=true;
  await page.getByRole('button',{name:'刷新账户'}).click();
  await page.getByText('会话已过期，请重新进入个人中心。',{exact:true}).waitFor();
  assert.equal(await page.locator('#account_gold_score').textContent(),'—');
  uid=77;premium=false;await login();
  assert.equal(await page.locator('#account-premium').textContent(),'未开通');
  expired=true;
  await page.getByRole('button',{name:'退出',exact:true}).focus();
  await page.keyboard.press('Space');
  await page.getByText('会话已过期，请重新进入个人中心。',{exact:true}).waitFor();

  accountMode=true;
  specialName='中文名字与VeryLongPlayerName'.repeat(8);
  await page.setViewportSize({width:360,height:820});
  await page.goto(origin+'/portal/');
  await page.getByRole('button',{name:'登录游戏账号'}).click();
  await page.getByLabel('游戏账号').fill('fixture');
  await page.getByLabel('密码',{exact:true}).fill('fixture-password');
  await page.getByRole('button',{name:'显示密码'}).click();
  assert.equal(await page.locator('#login-password').getAttribute('type'),'text');
  await page.getByRole('button',{name:'登录',exact:true}).click();
  await page.getByRole('heading',{name:specialName,exact:true}).waitFor();
  await page.getByRole('link',{name:'个人中心',exact:true}).click();
  await page.locator('#main_menu a[href="#profile"][aria-current="page"]').waitFor();
  assert.equal(await page.getByRole('link',{name:'个人中心',exact:true}).getAttribute('aria-current'),'page');
  assert.equal(await page.locator('#profile-xp').textContent(),'1,874,200');
  await page.getByRole('link',{name:'使用帮助',exact:true}).click();
  await page.locator('#help summary').first().click();
  await page.getByText('检查你输入的游戏账号和密码。',{exact:false}).waitFor();
  for(const width of [360,768,1024,1440]){
    await page.setViewportSize({width,height:820});
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth),true,`portal overflows at ${width}px`);
  }
  assert.deepEqual(errors,[]);
});
