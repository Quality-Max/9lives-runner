const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {validIOSRuntime, iosVersions} = require('../dist/ios-runtime');
const {validTargetSetup} = require('../dist/target-setup');
const runtime = {bundleId:'dev.ninelives.fixture',appSHA256:'a'.repeat(64),version:'1.0',build:'1',runtime:'com.apple.CoreSimulator.SimRuntime.iOS-18-5',deviceType:'com.apple.CoreSimulator.SimDeviceType.iPhone-16',os:'18.5',architecture:'arm64',xcode:'16.4',...iosVersions,worker:'b'.repeat(64),viewportWidth:'390',viewportHeight:'844'};

test('iOS metadata is closed, pinned, content-free and runtime-bound', () => {
  assert.equal(validIOSRuntime(runtime), true);
  for (const key of Object.keys(runtime)) {
    const missing = {...runtime}; delete missing[key];
    assert.equal(validIOSRuntime(missing), false, key);
    assert.equal(validIOSRuntime({...runtime,[key]:'private screen content'}), false, key);
  }
  for (const changes of [{os:'18.4'}, {screen:'private'}, {appium:'3.8.1'}, {xcuitest:'10.43.2'}, {viewportWidth:'0'}]) assert.equal(validIOSRuntime({...runtime,...changes}), false);
});

test('iOS metadata accepts real app version and build numbers', () => {
  for (const value of ['1234', '20261121', '2026.11.0', '1.2.3.4', '4294967295'])
    assert.equal(validIOSRuntime({...runtime, version:value, build:value}), true, value);
  for (const value of ['', '1.2.3.4.5', '12345678901', '1a', '1..2', '1.0 (42)'])
    assert.equal(validIOSRuntime({...runtime, build:value}), false, value);
  assert.equal(validIOSRuntime({...runtime, os:'1800.5', runtime:'com.apple.CoreSimulator.SimRuntime.iOS-1800-5'}), false);
});

test('a setup record names a closed open phase only', () => {
  const record = {classification:'mismatch', reason:'build-installed', stage:'open', phase:'install'};
  assert.equal(validTargetSetup(record), true);
  assert.equal(validTargetSetup({classification:'unknown', reason:'device-state-unknown', stage:'open'}), true);
  for (const changes of [{phase:'open_install'}, {phase:'/Users/me/App.app'}, {phase:''}, {stage:'recheck'},
    {classification:'dirty', reason:'extra-window', recovery:{method:'back', presses:1, restored:true}}])
    assert.equal(validTargetSetup({...record, ...changes}), false, JSON.stringify(changes));
});

test('iOS accepts a Flutter-sized app and limits aggregate app bytes', () => {
  const {iosAppDigest, iosInstalledDigest} = require('../dist/ios');
  const {createHash} = require('node:crypto');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), '9l-ios-size-'));
  try {
    const app = path.join(dir, 'app'), mib = 1024 * 1024;
    const data = Buffer.alloc(mib + 3, 42);
    fs.writeFileSync(path.join(dir, 'Info.plist'), 'x');
    // Keep this chunk-boundary fixture portable. The Unix test below
    // exercises executable bits, which Windows chmod cannot set.
    fs.writeFileSync(app, data, {mode: 0o644});
    assert.equal(iosAppDigest(dir), createHash('sha256')
      .update('["Info.plist",0,1]\nx["app",0,1048579]\n').update(data).digest('hex'));
    assert.equal(iosInstalledDigest(dir), createHash('sha256')
      .update('["Info.plist",1]\nx["app",1048579]\n').update(data).digest('hex'));
    fs.truncateSync(app, 283 * mib);
    assert.match(iosAppDigest(dir), /^[a-f0-9]{64}$/);
    fs.truncateSync(app, 512 * mib);
    assert.throws(() => iosAppDigest(dir), /app_limit/);
  } finally { fs.rmSync(dir, {recursive: true, force: true}); }
});

test('iOS tree digest binds names and contents', () => {
  const {iosAppDigest} = require('../dist/ios');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), '9l-ios-digest-'));
  try {
    fs.writeFileSync(path.join(dir,'Info.plist'),'fixture');
    fs.writeFileSync(path.join(dir,'app'),'one');
    const original = iosAppDigest(dir);
    fs.writeFileSync(path.join(dir,'app'),'two'); assert.notEqual(iosAppDigest(dir),original);
    fs.writeFileSync(path.join(dir,'app'),'one'); assert.equal(iosAppDigest(dir),original);
    fs.renameSync(path.join(dir,'app'),path.join(dir,'renamed')); assert.notEqual(iosAppDigest(dir),original);
  } finally { fs.rmSync(dir,{recursive:true,force:true}); }
});

// Windows chmod cannot set executable bits. Qualify the real Simulator app
// filesystem contract on Unix, while keeping names/content coverage everywhere.
test('iOS tree digest binds Unix executable modes and refuses links', {skip: process.platform === 'win32' ? 'requires Unix filesystem permissions' : false}, () => {
  const {iosAppDigest} = require('../dist/ios');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), '9l-ios-mode-'));
  try {
    fs.writeFileSync(path.join(dir,'Info.plist'),'fixture');
    fs.writeFileSync(path.join(dir,'app'),'one',{mode:0o644});
    const original = iosAppDigest(dir);
    fs.chmodSync(path.join(dir,'app'),0o755); assert.notEqual(iosAppDigest(dir),original);
    fs.symlinkSync(path.join(dir,'app'),path.join(dir,'alias')); assert.throws(()=>iosAppDigest(dir),/unsupported_app_tree/);
  } finally { fs.rmSync(dir,{recursive:true,force:true}); }
});

test('iOS installed digest ignores the installer mode rewrite but binds names and bytes', {skip: process.platform === 'win32' ? 'requires Unix filesystem permissions' : false}, () => {
  const {iosAppDigest, iosInstalledDigest} = require('../dist/ios');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), '9l-ios-installed-'));
  try {
    fs.writeFileSync(path.join(dir,'Info.plist'),'fixture');
    fs.writeFileSync(path.join(dir,'Kit'),'framework',{mode:0o755});
    const declared = iosAppDigest(dir), installed = iosInstalledDigest(dir);
    fs.chmodSync(path.join(dir,'Kit'),0o644);
    assert.notEqual(iosAppDigest(dir), declared); assert.equal(iosInstalledDigest(dir), installed);
    fs.writeFileSync(path.join(dir,'Kit'),'frameworK',{mode:0o644}); assert.notEqual(iosInstalledDigest(dir), installed);
  } finally { fs.rmSync(dir,{recursive:true,force:true}); }
});

// Synthetic transport coverage only. Real XCTest behavior is qualified by
// scripts/ios-smoke.cjs on macOS, including a deliberately broken native app.
test('owned iOS transport checks build/session identity, rejects ambiguous actions and cleans cancellation', async t => {
  const cp = require('node:child_process');
  const {EventEmitter} = require('node:events');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(),'9l-ios-transport-'));
  const original = {execFile:cp.execFile,spawn:cp.spawn,fetch:global.fetch,kill:process.kill,platform:Object.getOwnPropertyDescriptor(process,'platform'),scratch:process.env.NINELIVES_TARGET_SCRATCH_DIR};
  const commands=[], requests=[], kills=[];
  let keyboard=0, hittable='true', alert=false, alertSticks=false, ipad=false, elementRect={x:30,y:712,width:300,height:50}, values=[];
  let bio=false, grant='2', screens=['a','b','b'], screenCalls=0, grantSessions=[];
  let owned, staged, installedApp, tamper=false, bundleVersion='1', elements=1, hold=false, clicks=0, foreign=false, architectures='arm64 x86_64', shutdownFails=false, deleteFails=false, inventoryFails=false, createOutput, wdaBundle='com.facebook.WebDriverAgentRunner.xctrunner';
  const udid='12345678-1234-1234-1234-123456789abc';
  const c=()=>({signal:new AbortController().signal,deadlineMs:Date.now()+10000});
  try {
    Object.defineProperty(process,'platform',{value:'darwin'});
    process.env.NINELIVES_TARGET_SCRATCH_DIR=dir;
    for (const [name,version] of [['appium',iosVersions.appium],['appium-xcuitest-driver',iosVersions.xcuitest]]) {
      fs.mkdirSync(path.join(dir,'node_modules',name),{recursive:true});
      fs.writeFileSync(path.join(dir,'node_modules',name,'package.json'),JSON.stringify({version}));
    }
    const source=path.join(dir,'Fixture.app');fs.mkdirSync(source);fs.writeFileSync(path.join(source,'Info.plist'),'fixture');
    // An app with an embedded framework and a private resource, as shipped apps have (#293).
    fs.writeFileSync(path.join(source,'Fixture'),'main',{mode:0o755});
    fs.mkdirSync(path.join(source,'Frameworks/Kit.framework'),{recursive:true});
    fs.writeFileSync(path.join(source,'Frameworks/Kit.framework/Kit'),'framework',{mode:0o755});
    fs.writeFileSync(path.join(source,'secret.dat'),'resource',{mode:0o600});
    const wdaProducts=path.join(dir,'Products'),wdaRunner='Debug-iphonesimulator/WebDriverAgentRunner-Runner.app';
    fs.mkdirSync(path.join(wdaProducts,wdaRunner),{recursive:true});fs.writeFileSync(path.join(wdaProducts,wdaRunner,'Info.plist'),'runner');
    fs.writeFileSync(path.join(wdaProducts,'WebDriverAgentRunner.xctestrun'),'run');
    cp.execFile=(file,args,opts,callback)=>{
      commands.push(args);
      let output='';
      if (file.endsWith('sqlite3')) {
        assert.equal(args[0],path.join(dir,'devices',udid,'data','Library/TCC/TCC.db'));
        if(args[1].startsWith('INSERT')) grantSessions.push(requests.filter(r=>r.pathname.endsWith('/session')).length);
        output=args[1].startsWith('SELECT')?grant:'';
      }
      else if (file.endsWith('PlistBuddy')) output=({CFBundleIdentifier:args[2]===path.join(wdaProducts,wdaRunner,'Info.plist')?wdaBundle:runtime.bundleId,DTPlatformName:'iphonesimulator',CFBundleShortVersionString:'1.0',CFBundleVersion:bundleVersion})[args[1].slice(7)];
      else if (file.endsWith('xcodebuild')) output='Xcode 16.4\nBuild version synthetic';
      else if (args[1]==='list'&&args[2]==='runtimes') output=JSON.stringify({runtimes:[{identifier:runtime.runtime,isAvailable:true,version:'18.5'}]});
      else if (args[1]==='create') { owned={name:args[2],udid,deviceTypeIdentifier:runtime.deviceType,state:'Shutdown'};output=createOutput??udid; }
      else if (args[1]==='list'&&args[2]==='devices') {
        assert.ok(opts.timeout<=30000);
        if(inventoryFails) {queueMicrotask(()=>callback(Error('synthetic inventory failure')));return new EventEmitter();}
        output=JSON.stringify({devices:{[runtime.runtime]:owned?[owned]:[]}});
      }
      else if (args[1]==='shutdown' && shutdownFails) {
        assert.equal(args[2],udid);assert.ok(opts.timeout<=15000);
        queueMicrotask(()=>callback(Error('synthetic shutdown failure')));return new EventEmitter();
      }
      else if (args[1]==='delete') {
        assert.equal(args[2],udid);assert.ok(opts.timeout<=30000);
        if(deleteFails) {queueMicrotask(()=>callback(Error('synthetic deletion failure')));return new EventEmitter();}
        owned=undefined;
      }
      else if (args[1]==='boot') owned.state='Booted';
      else if (args[1]==='getenv'&&bio&&args[3]==='HOME') output=path.join(dir,'devices',udid,'data');
      else if (args[1]==='getenv') {assert.deepEqual(args,['simctl','getenv',udid,'SIMULATOR_ARCHS']);output=architectures;}
      else if (args[1]==='spawn'&&bio) assert.equal(args[2],udid);
      else if (args[1]==='spawn') throw Error('Simulator runtime has no uname executable');
      else if (args[1]==='io') {
        assert.deepEqual(args.slice(2,5),[udid,'screenshot','--type=png']);
        fs.writeFileSync(args[5],screens[Math.min(screenCalls++,screens.length-1)]);
      }
      else if (args[1]==='install') {
        // Like the Simulator installer: same names and bytes in a container of
        // its own, with every file but the main executable rewritten to 0644.
        staged=args[3];installedApp=path.join(dir,'container',path.basename(path.dirname(staged)),'Fixture.app');
        fs.rmSync(installedApp,{recursive:true,force:true});fs.cpSync(staged,installedApp,{recursive:true});
        for (const file of fs.readdirSync(installedApp,{recursive:true})) {
          const full=path.join(installedApp,file);
          if (fs.statSync(full).isFile()) fs.chmodSync(full,file==='Fixture'?0o755:0o644);
        }
        if (tamper) fs.writeFileSync(path.join(installedApp,'Frameworks/Kit.framework/Kit'),'frameworK');
      }
      else if (args[1]==='get_app_container') output=installedApp;
      queueMicrotask(()=>callback(null,output));
      return new EventEmitter();
    };
    cp.spawn=()=>Object.assign(new EventEmitter(),{pid:2147483647,exitCode:null,signalCode:null});
    const signalError = code => Object.assign(Error(code), {code});
    process.kill=(pid,signal)=>{
      assert.equal(pid,-2147483647);
      if (signal === 0) {
        if (kills.at(-1) === 'SIGKILL') throw signalError('ESRCH');
      } else kills.push(signal);
      return true;
    };
    global.fetch=async (url,init={})=>{
      const pathname=new URL(url).pathname; const body=init.body?JSON.parse(init.body):undefined;
      requests.push({pathname,body}); let value=null;
      if(pathname.endsWith('/status')) value={ready:true};
      else if(pathname.endsWith('/session')) value={sessionId:'session-1',capabilities:{udid:foreign?'foreign':udid,platformName:'iOS'}};
      else if(pathname.endsWith('/window/rect')) value={x:0,y:0,width:390,height:844};
      else if(pathname.endsWith('/window/size')) return new Response(JSON.stringify({value:{error:'unknown command'}}),{status:404});
      else if(pathname.endsWith('/elements')&&body.using==='-ios class chain') {
        assert.equal(body.value,'**/XCUIElementTypeKeyboard');
        value=Array.from({length:keyboard},(_,i)=>({'element-6066-11e4-a52e-4f735466cecf':`keyboard-${i}`}));
      }
      else if(pathname.endsWith('/attribute/hittable')) value=hittable;
      else if(pathname.endsWith('/rect')) value=pathname.includes('/keyboard-')?{x:0,y:561,width:393,height:233}:elementRect;
      else if(pathname.endsWith('/alert/text')) {
        if(!alert) return new Response(JSON.stringify({value:{error:'no such alert',message:'none'}}),{status:404});
        value='“Finance” Would Like to Send You Notifications';
      }
      else if(pathname.endsWith('/execute/sync')&&body.script==='mobile: alert') {
        if(body.args[0].action==='getButtons') value=['Don’t Allow','Allow'];
        else {assert.deepEqual(body.args[0],{action:'accept',buttonLabel:'Allow'});if(!alertSticks) alert=false;}
      }
      else if(pathname.endsWith('/execute/sync')&&body.script==='mobile: hideKeyboard') {
        if(!ipad) return new Response(JSON.stringify({value:{error:'invalid element state',message:'Did not know how to dismiss the keyboard'}}),{status:500});
        keyboard=0;
      }
      else if(/\/element\/[^/]+\/value$/.test(pathname)) values.push(body.text);
      else if(pathname.endsWith('/elements')) {
        assert.match(body.value,/^name == "[a-z]+" AND label != "[a-z]+"$/);
        value=Array.from({length:elements},(_,i)=>({'element-6066-11e4-a52e-4f735466cecf':`element-${i}`}));
      } else if(pathname.endsWith('/click')) {
        clicks++;
        if(hold) return new Promise((_,reject)=>init.signal.addEventListener('abort',()=>reject(Error('private driver payload')),{once:true}));
      } else if(pathname.endsWith('/displayed')||pathname.endsWith('/enabled')) value=true;
      else if(pathname.endsWith('/text')) value='Sent $5';
      return new Response(JSON.stringify({value}),{status:200});
    };
    delete require.cache[require.resolve('../dist/ios')];
    const {iosTargetDriver,iosAppDigest}=require('../dist/ios');
    const opts={appId:'finance',app:source,appSHA256:iosAppDigest(source),bundleId:runtime.bundleId,runtime:runtime.runtime,deviceType:runtime.deviceType,toolsRoot:dir};
    // The engine removes the device from this record if the worker is stopped
    // before close. It exists exactly while the device may exist.
    const records=()=>fs.readdirSync(dir).filter(name=>name.endsWith('.owned.json'));
    let driver=iosTargetDriver(opts);
    await driver.open(c());assert.equal(validIOSRuntime(driver.runtime()),true);assert.equal(driver.runtime().architecture,'arm64');
    assert.equal(driver.setup(), undefined, 'successful open has no interrupted phase');
    assert.equal(records().length,1);assert.match(records()[0],/^9l-ios-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\.owned\.json$/);
    assert.deepEqual(JSON.parse(fs.readFileSync(path.join(dir,records()[0]),'utf8')),
      {version:1,name:records()[0].replace('.owned.json',''),runtime:runtime.runtime,deviceType:runtime.deviceType});
    assert.equal(owned.name,records()[0].replace('.owned.json',''));
    // The test presents itself as macOS; the real host decides whether modes exist.
    if(original.platform.value!=='win32') assert.equal(fs.statSync(path.join(dir,records()[0])).mode&0o777,0o600);
    await driver.reset(c());
    const [handle]=await driver.observeTestId('send',c());
    elements=2;await assert.rejects(handle.tap(c()),/ambiguous_control/);assert.equal(clicks,0);
    elements=0;await assert.rejects(handle.tap(c()),/missing_control/);assert.equal(clicks,0);
    elements=1;assert.equal(await handle.text(c()),'Sent $5');
    hold=true;
    const pending=assert.rejects(handle.tap(c()),/transport_or_driver_failed/);
    while(!clicks) await new Promise(resolve=>setImmediate(resolve));
    await driver.close();await pending;
    assert.equal(clicks,1);assert.equal(owned,undefined);assert.deepEqual(kills,['SIGTERM','SIGKILL']);
    assert.deepEqual(records(),[]);
    assert.equal(commands.some(args=>args.includes('all')),false);
    assert.equal(fs.existsSync(path.dirname(staged)),false);
    await t.test('native startup reports the failed XCTest connection, launch or viewport read', async t => {
      const {nativeIOSTargetDriver} = require('../dist/ios');
      const {toolsRoot, ...options} = opts;
      const agentProducts = path.join(dir, 'AgentProducts');
      const host = 'Debug-iphonesimulator/NineLives-Runner.app', plugin = 'PlugIns/NineLives.xctest';
      fs.mkdirSync(path.join(agentProducts, host, plugin), {recursive:true});
      fs.writeFileSync(path.join(agentProducts, host, plugin, 'Info.plist'), 'fixture');
      fs.writeFileSync(path.join(agentProducts, 'NineLives_fixture.xctestrun'), 'plan');
      const sockets = process.env.NINELIVES_TARGET_SOCKET_DIR;
      process.env.NINELIVES_TARGET_SOCKET_DIR = path.parse(dir).root;
      t.after(() => {
        if (sockets === undefined) delete process.env.NINELIVES_TARGET_SOCKET_DIR;
        else process.env.NINELIVES_TARGET_SOCKET_DIR = sockets;
      });
      let fault;
      const templateUDID = 'AAAAAAAA-1234-1234-1234-123456789ABC';
      const source = {name:'9l-template-test', udid:templateUDID, deviceTypeIdentifier:runtime.deviceType,
        isAvailable:true, state:'Shutdown'};
      let template, cloneReply, apps;
      const exec = cp.execFile;
      t.mock.method(cp, 'execFile', (file, args, options, done) => {
        if (template && args[1] === 'list' && args[2] === 'devices') {
          return done(null, JSON.stringify({devices:{[runtime.runtime]:[template, ...(owned ? [owned] : [])]}}));
        }
        if (args[1] === 'clone') {
          commands.push(args);
          assert.equal(args[2], templateUDID);
          owned = {...source, name:args[3], udid};
          return done(null, cloneReply);
        }
        if (args[1] === 'listapps') {
          commands.push(args);
          return done(null, apps);
        }
        if (args[1] === 'Print :CFBundleExecutable') return done(null, 'Fixture');
        if (file.endsWith('plutil') && args[0] === '-convert') {
          assert.deepEqual(args, ['-convert','json','-o','-','--','-']);
          // Exercise the real plist parser on macOS. Other hosts supply the
          // JSON output through the same pipe to exercise the record checks.
          if (original.platform.value === 'darwin') return original.execFile(file, args, options, done);
          const {Writable} = require('node:stream');
          return {stdin:new Writable({write(chunk, encoding, finish) {
            assert.equal(chunk.toString(), apps);
            done(null, chunk.toString());
            finish();
          }})};
        }
        if (file.endsWith('plutil')) {
          const fields = {TestHostBundleIdentifier:'dev.ninelives.Agent.xctrunner',
            TestHostPath:'__TESTROOT__/' + host, TestBundlePath:'__TESTHOST__/' + plugin};
          return done(null, fields[args[1].split('.').at(-1)] || '');
        }
        if (args[1] === 'launch' && fault === 'session') return done(Error('launch failed'));
        return exec(file, args, options, done);
      });
      let connection, startup, viewport, capabilityError; const agentOps = [];
      t.mock.method(require('../dist/ios-agent'), 'connectIOSAgent', async (...args) => {
        connection = args[6];
        startup = args[8];
        if (fault === 'server') throw Error('agent unavailable');
        if (fault === 'none') return {close() {}, async call(_, operation) {
          agentOps.push(operation);
          if (operation === 'supports') {
            if (capabilityError) throw capabilityError;
            return ['true'];
          }
          if (operation === 'screen-digest') return ['a'.repeat(64)];
          if (operation === 'terminate' || operation === 'activate') return [];
          assert.equal(operation, 'viewport');
          return ['390', '844'];
        }};
        return {close() {}, async call(ctx) { viewport = ctx; throw Error('viewport unavailable'); }};
      });
      for (fault of ['server', 'session', 'metadata']) {
        const native = nativeIOSTargetDriver({...options, agentProducts});
        const opening = {...c(), deadlineMs: Date.now() + 600000};
        try {
          await assert.rejects(native.open(opening), error => error.record?.phase === fault && validTargetSetup(error.record));
          assert.equal(connection.deadlineMs, opening.deadlineMs);
          if (fault === 'metadata') {
            assert.equal(viewport.signal, connection.signal);
            assert.ok(viewport.deadlineMs >= opening.deadlineMs - 300000);
            assert.ok(viewport.deadlineMs <= Date.now() + 300000);
          }
          assert.equal(native.setup().phase, fault);
          assert.equal(Object.keys(native.openTimings()).at(-1), fault);
          // The driver exposes the same milestones the agent connection records.
          assert.deepEqual(native.agentTimings(), {});
          startup.begin(); startup.mark('installed');
          assert.deepEqual(Object.keys(native.agentTimings()), ['installed']);
          assert.equal(native.runtime(), undefined);
        } finally { await native.close(); }
        assert.equal(owned, undefined);
      }
      await t.test('legacy agent rejects the new probe but stays usable, transport failures still fail open', async () => {
        const {DeviceReplyError, DeviceDisconnectedError} = require('../dist/device-protocol');
        fault = 'none';
        for (capabilityError of [new DeviceReplyError('invalid'), new DeviceDisconnectedError('connection_closed')]) {
          const native = nativeIOSTargetDriver({...options, agentProducts});
          try {
            if (capabilityError instanceof DeviceReplyError) {
              await native.open(c());
              assert.equal(native.screenDigest, undefined);
              assert.deepEqual(await native.viewport(c()), {width: 390, height: 844});
            } else {
              await assert.rejects(native.open(c()), error => error.record?.phase === 'metadata');
            }
          } finally { await native.close(); }
        }
        capabilityError = undefined;
      });
      await t.test('clean open installs and launches once, and an explicit reset still reinstalls', async () => {
        fault = 'none';
        commands.length = 0;
        const native = nativeIOSTargetDriver({...options, agentProducts});
        const actions = () => commands.map(a => a[1]).filter(op => ['install','launch','uninstall'].includes(op));
        try {
          assert.equal(native.screenDigest, undefined);
          await native.openClean(c());
          assert.equal(await native.screenDigest(c()), 'a'.repeat(64));
          assert.equal(Object.keys(native.openTimings()).at(-1), 'metadata');
          assert.ok(validIOSRuntime(native.runtime()));
          assert.deepEqual(actions(), ['install','launch']);
          await native.reset(c());
          assert.deepEqual(actions(), ['install','launch','uninstall','install','launch']);
          // The supported restart stays in the XCTest session: no simctl
          // terminate or launch, and the first frame is read after activation.
          agentOps.length = 0;
          await native.terminate(c());
          await native.activate(c());
          assert.deepEqual(agentOps, ['terminate','activate','viewport']);
          assert.deepEqual(actions(), ['install','launch','uninstall','install','launch']);
          assert.equal(commands.some(a => a[1] === 'terminate'), false);
        } finally { await native.close(); }
        assert.equal(owned, undefined);
      });
      await t.test('template startup protects the source and recovers a clone even after lost stdout', async () => {
        fault = 'server'; // a valid clone reaches the mocked XCTest connection
        const system = {ApplicationType:'System', CFBundleIdentifier:'com.apple.example'};
        const inventory = {'com.apple.example':system};
        const clean = JSON.stringify(inventory);
        const prefix = '{\n"com.apple.example" = {\nApplicationType = System;\nCFBundleIdentifier = "com.apple.example";\n};\n';
        const withOther = other => JSON.stringify({...inventory, 'com.apple.other':other});
        for (const [changes, reply, list, expected] of [
          [{state:'Booted'}, udid, clean, 'runtime'],
          [{name:'personal'}, udid, clean, 'runtime'],
          [{isAvailable:false}, udid, clean, 'runtime'],
          [{deviceTypeIdentifier:'other'}, udid, clean, 'runtime'],
          [{udid:'other'}, udid, clean, 'runtime'],
          [{}, '', clean, 'create'],
          [{}, templateUDID, clean, 'create'],
          [{}, 'AAAAAAAA-0000-0000-0000-123456789ABC', clean, 'create'],
          [{}, udid, '', 'install'],
          [{}, udid, prefix + '"com.apple.other" = {', 'install'],
          [{}, udid, prefix + '"com.apple.other" = {};\n}', 'install'],
          [{}, udid, clean.slice(0,-1), 'install'],
          [{}, udid, '{}', 'install'],
          [{}, udid, JSON.stringify([system]), 'install'],
          [{}, udid, withOther({}), 'install'],
          [{}, udid, withOther({ApplicationType:'System'}), 'install'],
          [{}, udid, withOther({CFBundleIdentifier:'com.apple.other'}), 'install'],
          [{}, udid, withOther(system), 'install'],
          [{}, udid, withOther({ApplicationType:'User', CFBundleIdentifier:'com.apple.other'}), 'install'],
          [{}, udid, withOther({...system, CFBundleIdentifier:'com.apple.other'}), 'server'],
          [{}, udid, clean, 'server'],
        ]) {
          template = {...source, ...changes};
          cloneReply = reply;
          apps = list;
          commands.length = 0;
          const native = nativeIOSTargetDriver({...options, agentProducts, templateUDID});
          try {
            await assert.rejects(native.open(c()), error => error.record?.phase === expected && validTargetSetup(error.record));
          } finally { await native.close(); }
          assert.equal(commands.some(a => a[1] === 'create'), false);
          assert.equal(commands.some(a => a[1] === 'clone'), expected !== 'runtime');
          assert.equal(commands.some(a => a[1] === 'boot'), ['install','server'].includes(expected));
          assert.equal(commands.some(a => a[1] === 'install'), expected === 'server');
          for (const cmd of commands.filter(a => ['boot','listapps','shutdown','delete'].includes(a[1]))) assert.equal(cmd[2], udid);
          assert.equal(owned, undefined);
          assert.deepEqual(records(), []);
        }
      });
    });
    // macOS can deny escalation while the group is exiting. Only a later
    // ESRCH confirms that no member is left, including after the leader exits.
    for (const disappears of [true, false]) {
      const signals = [];
      let probes = 0;
      process.kill = (pid, signal) => {
        assert.equal(pid, -2147483647);
        if (signal !== 0) signals.push(signal);
        if (signals.at(-1) === 'SIGKILL') {
          if (signal === 0 && ++probes > 1 && disappears) throw signalError('ESRCH');
          throw signalError('EPERM');
        }
        return true;
      };
      driver=iosTargetDriver(opts);await driver.open(c());
      if (disappears) await driver.close();
      else await assert.rejects(driver.close(), /cleanup_failed/);
      assert.deepEqual(signals, ['SIGTERM','SIGKILL']);
      assert.ok(probes >= 2);
      assert.equal(owned, undefined);
      assert.deepEqual(records(), []);
      assert.equal(fs.existsSync(path.dirname(staged)), false);
    }
    // When TERM is enough, never send a second signal to the old group ID.
    const graceful = [];
    process.kill = (pid, signal) => {
      assert.equal(pid, -2147483647);
      if (signal === 0) throw signalError('ESRCH');
      graceful.push(signal);
      return true;
    };
    driver=iosTargetDriver(opts);await driver.open(c());await driver.close();
    assert.deepEqual(graceful, ['SIGTERM']);
    driver=iosTargetDriver({...opts,appSHA256:'0'.repeat(64)});
    await assert.rejects(driver.open(c()),e=>e.record?.classification==='mismatch'&&e.record.reason==='build-digest'&&e.record.phase==='artifact'&&validTargetSetup(e.record));
    assert.deepEqual(records(),[]);await driver.close();
    architectures='x86_64';driver=iosTargetDriver(opts);
    await driver.open(c());assert.equal(driver.runtime().architecture,'x86_64');await driver.close();
    for (architectures of ['', 'unknown', 'arm64 unknown']) {
      const sessions=requests.filter(r=>r.pathname.endsWith('/session')).length;
      driver=iosTargetDriver(opts);
      await assert.rejects(driver.open(c()),e=>e.record?.classification==='unknown'&&e.record.phase==='architecture'&&e.cause?.message==='9lives iOS: open_architecture');
      await driver.close();assert.equal(owned,undefined);
      assert.equal(requests.filter(r=>r.pathname.endsWith('/session')).length,sessions);
    }
    architectures='arm64';
    // The installer's mode rewrite is accepted above; changed bytes are not.
    tamper=true;driver=iosTargetDriver(opts);
    await assert.rejects(driver.open(c()),e=>e.record?.classification==='mismatch'&&e.record.reason==='build-installed'&&e.record.phase==='install'&&e.cause?.message==='9lives iOS: open_install');await driver.close();assert.equal(owned,undefined);
    tamper=false;
    // A build number outside the closed metadata shape rejects the app, not the device.
    bundleVersion='1.0 (42)';driver=iosTargetDriver(opts);
    await assert.rejects(driver.open(c()),e=>e.record?.classification==='mismatch'&&e.record.reason==='runtime-metadata'&&e.record.phase==='metadata'&&e.cause?.message==='9lives iOS: open_metadata');await driver.close();assert.equal(owned,undefined);
    bundleVersion='1';
    foreign=true;driver=iosTargetDriver(opts);
    await assert.rejects(driver.open(c()),e=>e.record?.classification==='unknown'&&e.record.reason==='device-state-unknown'&&e.record.phase==='session'&&e.cause?.message==='9lives iOS: open_session');await driver.close();assert.equal(owned,undefined);
    foreign=false;shutdownFails=true;driver=iosTargetDriver(opts);
    await driver.open(c());await driver.close();assert.equal(owned,undefined);
    deleteFails=true;driver=iosTargetDriver(opts);await driver.open(c());
    await assert.rejects(driver.close(),/cleanup_failed/);assert.equal(owned.udid,udid);
    assert.equal(fs.existsSync(path.dirname(staged)),false);
    // A device this worker could not remove stays recorded for the engine.
    assert.deepEqual(records(),[`${owned.name}.owned.json`]);fs.rmSync(path.join(dir,records()[0]));
    // An inventory that cannot answer must not cost deletion its turn: the
    // device goes, and only the unconfirmed absence fails cleanup.
    owned=undefined;deleteFails=false;shutdownFails=false;driver=iosTargetDriver(opts);await driver.open(c());
    inventoryFails=true;commands.length=0;
    await assert.rejects(driver.close(),/cleanup_failed/);assert.equal(owned,undefined);
    assert.deepEqual(commands.map(args=>args[1]),['shutdown','delete','list']);
    assert.equal(records().length,1,'unconfirmed absence stays recorded');fs.rmSync(path.join(dir,records()[0]));
    inventoryFails=false;
    // A create that registers a device but loses its output is recovered by
    // the owned name; a malformed identifier is never passed to simctl.
    createOutput='not-a-device';driver=iosTargetDriver(opts);
    await assert.rejects(driver.open(c()),e=>e.cause?.message==='9lives iOS: open_create');
    assert.equal(records().length,1,'a create with lost output is recorded');
    commands.length=0;await driver.close();assert.equal(owned,undefined);
    assert.deepEqual(commands.map(args=>args.slice(1,3)),[['list','devices'],['shutdown',udid],['delete',udid],['list','devices']]);
    assert.deepEqual(records(),[]);
    createOutput=undefined;
    // Every session is headless and loopback-bound with private derived data.
    // Without products WebDriverAgent is compiled there; with them a private
    // copy is only run, and a wrong runner is refused before any device exists.
    const sessionCaps=()=>requests.filter(r=>r.pathname.endsWith('/session')).at(-1).body.capabilities.alwaysMatch;
    const copied=()=>path.join(sessionCaps()['appium:derivedDataPath'],'Build/Products');
    driver=iosTargetDriver(opts);await driver.open(c());
    assert.equal(sessionCaps()['appium:isHeadless'],true);assert.equal(sessionCaps()['appium:wdaBindingIP'],'127.0.0.1');
    assert.equal(sessionCaps()['appium:useNewWDA'],true);assert.equal(path.basename(sessionCaps()['appium:derivedDataPath']),'wda');
    assert.equal('appium:usePrebuiltWDA' in sessionCaps(),false);assert.equal(fs.existsSync(copied()),false);await driver.close();
    driver=iosTargetDriver({...opts,wdaProducts});await driver.open(c());
    assert.equal(sessionCaps()['appium:usePrebuiltWDA'],true);assert.equal(sessionCaps()['appium:isHeadless'],true);
    assert.notEqual(copied(),wdaProducts);
    assert.equal(fs.readFileSync(path.join(copied(),wdaRunner,'Info.plist'),'utf8'),'runner');
    assert.equal(fs.readFileSync(path.join(copied(),'WebDriverAgentRunner.xctestrun'),'utf8'),'run');
    const scratch=copied();await driver.close();assert.equal(owned,undefined);
    assert.equal(fs.existsSync(scratch),false);assert.equal(fs.existsSync(path.join(wdaProducts,wdaRunner,'Info.plist')),true);
    const previousWdaBundle=wdaBundle;wdaBundle='dev.example.other';commands.length=0;driver=iosTargetDriver({...opts,wdaProducts});
    await assert.rejects(driver.open(c()),e=>e.record?.classification==='unknown'&&e.record.phase==='wda'&&e.cause?.message==='9lives iOS: open_wda');
    await driver.close();assert.equal(commands.some(args=>args[1]==='create'),false);
    // A WebDriverAgent tree the driver refuses (here a symlink) is a WDA
    // preparation failure, not a rejected app, although it raises the same
    // tree code an app would.
    wdaBundle=previousWdaBundle;commands.length=0;
    const link=path.join(wdaProducts,'link');fs.symlinkSync(path.join(wdaProducts,wdaRunner),link);
    driver=iosTargetDriver({...opts,wdaProducts});
    await assert.rejects(driver.open(c()),e=>e.record?.classification==='unknown'&&e.record.reason==='device-state-unknown'&&e.record.phase==='wda'&&e.cause?.message==='9lives iOS: open_wda');
    await driver.close();fs.rmSync(link);assert.equal(commands.some(args=>args[1]==='create'),false);
    // The larger app budget does not apply to prebuilt WebDriverAgent products.
    const largeProduct = path.join(wdaProducts, 'product');
    fs.writeFileSync(largeProduct, '');
    fs.truncateSync(largeProduct, 256 * 1024 * 1024);
    driver = iosTargetDriver({...opts, wdaProducts});
    await assert.rejects(driver.open(c()), e => e.record?.phase === 'wda' && e.record.classification === 'unknown');
    await driver.close();
    fs.rmSync(largeProduct);
    assert.equal(commands.some(args => args[1] === 'create'), false);
    assert.deepEqual(records(),[]);
    assert.throws(()=>iosTargetDriver({...opts,wdaProducts:'relative/Products'}),/invalid_options/);
    // Keyboard and system alerts: Return submits once; the keyboard is read
    // from the app's hierarchy; an iPhone keyboard that cannot be closed
    // fails instead of being closed through the app; a tap under the
    // keyboard or a system alert is refused before any click; an alert is
    // answered only with a button it offers, and must then close.
    hold=false;driver=iosTargetDriver(opts);await driver.open(c());
    const [field]=await driver.observeTestId('send',c());
    values=[];await field.submit(c());assert.deepEqual(values,['\n']);
    keyboard=0;assert.equal(await driver.keyboardShown(c()),false);
    keyboard=1;assert.equal(await driver.keyboardShown(c()),true);
    const short=()=>({signal:new AbortController().signal,deadlineMs:Date.now()+3000});
    await assert.rejects(driver.hideKeyboard(short()),/keyboard_not_hidden/);
    ipad=true;await driver.hideKeyboard(c());assert.equal(keyboard,0);ipad=false;
    await driver.hideKeyboard(c());
    clicks=0;keyboard=1;hittable='false';
    await assert.rejects(field.tap(c()),/covered_by_keyboard/);assert.equal(clicks,0);
    keyboard=0;alert=true;
    await assert.rejects(field.tap(c()),/covered_by_system_alert/);assert.equal(clicks,0);
    // Not hittable for another reason: the tap is unchanged.
    alert=false;await field.tap(c());assert.equal(clicks,1);
    hittable='true';keyboard=1;elementRect={x:30,y:100,width:300,height:50};await field.tap(c());assert.equal(clicks,2);keyboard=0;
    alert=true;await driver.answerAlert('Allow',c());assert.equal(alert,false);
    alert=true;await assert.rejects(driver.answerAlert('Allow now',c()),/missing_alert_button/);assert.equal(alert,true,'a refused answer presses nothing');
    alertSticks=true;await assert.rejects(driver.answerAlert('Allow',short()),/alert_not_answered/);alertSticks=false;alert=false;
    await assert.rejects(driver.answerAlert('Allow',short()),/missing_alert/);
    for (const bad of ['', 'x'.repeat(65), 'Allow\n', 7]) await assert.rejects(driver.answerAlert(bad,c()),/invalid_value/);
    await driver.close();assert.equal(owned,undefined);
    // Biometrics: enrollment and Face ID permission are set on the owned
    // device after install and before the session launches the app, and
    // again after reset reinstalls it; the face is presented once the
    // display has settled, through both sensor notifications.
    assert.equal(iosTargetDriver(opts).biometric,undefined,'no biometrics without the opt-in');
    for (const biometrics of [{enrolled:'yes'},{enrolled:true,face:1},null,[]]) assert.throws(()=>iosTargetDriver({...opts,biometrics}),/invalid_options/);
    bio=true;commands.length=0;grantSessions=[];
    // The job list is read once while the session starts, to warm the host's sampler.
    const notifications=()=>commands.filter(args=>args[1]==='spawn').map(args=>args.slice(3).join(' ')).filter(text=>text!=='launchctl list');
    const sessionsBefore=requests.filter(r=>r.pathname.endsWith('/session')).length;
    driver=iosTargetDriver({...opts,biometrics:{enrolled:true}});await driver.open(c());
    assert.deepEqual(notifications(),['notifyutil -s com.apple.BiometricKit.enrollmentChanged 1','notifyutil -p com.apple.BiometricKit.enrollmentChanged','launchctl stop com.apple.tccd']);
    assert.deepEqual(grantSessions,[sessionsBefore],'permission granted before the session launched the app');
    const insert=commands.find(args=>args[1]?.startsWith?.('INSERT'));
    assert.match(insert[1],/VALUES \('kTCCServiceFaceID', 'dev\.ninelives\.fixture', 0, 2, 2, 1\)$/);
    commands.length=0;
    await driver.biometric('match',c());
    assert.equal(screenCalls,3,'waited until two captures were equal');
    assert.deepEqual(notifications(),['notifyutil -p com.apple.BiometricKit_Sim.pearl.match','notifyutil -p com.apple.BiometricKit_Sim.fingerTouch.match']);
    assert.deepEqual(fs.readdirSync(path.dirname(sessionCaps()['appium:derivedDataPath'])).filter(name=>name.startsWith('display-')),[],'no capture is kept');
    commands.length=0;screenCalls=0;await driver.biometric('nomatch',c());
    assert.deepEqual(notifications().slice(-2),['notifyutil -p com.apple.BiometricKit_Sim.pearl.nomatch','notifyutil -p com.apple.BiometricKit_Sim.fingerTouch.nomatch']);
    await assert.rejects(driver.biometric('maybe',c()),/invalid_value/);
    // A display that never settles is refused within the bound; nothing is sent.
    commands.length=0;screens=['a','b'];screenCalls=0;let flip=0;
    const changing=screens;screens=new Proxy(changing,{get:(t,k)=>k==='length'?Infinity:typeof k==='string'&&/^\d+$/.test(k)?String(flip++):t[k]});
    await assert.rejects(driver.biometric('match',{signal:new AbortController().signal,deadlineMs:Date.now()+2500}),/display_not_settled/);
    assert.deepEqual(notifications(),[]);screens=['a','a'];
    // reset reinstalls the app and grants again before activating it.
    grantSessions=[];await driver.reset(c());assert.equal(grantSessions.length,1);
    await driver.close();assert.equal(owned,undefined);
    // Without enrollment, nothing is granted; a grant that does not read back fails open at install.
    commands.length=0;driver=iosTargetDriver({...opts,biometrics:{enrolled:false}});await driver.open(c());
    assert.deepEqual(notifications(),['notifyutil -s com.apple.BiometricKit.enrollmentChanged 0','notifyutil -p com.apple.BiometricKit.enrollmentChanged']);
    assert.equal(commands.some(args=>String(args[1]).startsWith('INSERT')),false);await driver.close();
    grant='0';driver=iosTargetDriver({...opts,biometrics:{enrolled:true}});
    await assert.rejects(driver.open(c()),e=>e.record?.phase==='install'&&e.cause?.message==='9lives iOS: open_install');
    await driver.close();assert.equal(owned,undefined);
  } finally {
    cp.execFile=original.execFile;cp.spawn=original.spawn;global.fetch=original.fetch;process.kill=original.kill;
    Object.defineProperty(process,'platform',original.platform);
    if(original.scratch===undefined) delete process.env.NINELIVES_TARGET_SCRATCH_DIR;else process.env.NINELIVES_TARGET_SCRATCH_DIR=original.scratch;
    delete require.cache[require.resolve('../dist/ios')];fs.rmSync(dir,{recursive:true,force:true});
  }
});

test('iOS reporter emits bounded metadata only for the matching target', () => {
  const keys=['NINELIVES_ENGINE_PROTOCOL','NINELIVES_RUN_ID','NINELIVES_JOB_ID','NINELIVES_ATTEMPT_ID','NINELIVES_ENGINE_EVENTS','NINELIVES_TARGET'];
  const saved=Object.fromEntries(keys.map(key=>[key,process.env[key]]));
  const dir=fs.mkdtempSync(path.join(os.tmpdir(),'9l-ios-reporter-'));
  try {
    Object.assign(process.env,{NINELIVES_ENGINE_PROTOCOL:'9l.engine/1',NINELIVES_RUN_ID:'run-1',NINELIVES_JOB_ID:'job-001',NINELIVES_ATTEMPT_ID:'job-001-attempt-001'});
    const Reporter=require('../dist/reporter').default;
    const run=(target,body,contentType='application/vnd.9l.ios-runtime+json')=>{
      const events=path.join(dir,`${Math.random()}.ndjson`);
      Object.assign(process.env,{NINELIVES_TARGET:target,NINELIVES_ENGINE_EVENTS:events});
      const reporter=new Reporter();
      reporter.onTestEnd({id:'test-1',expectedStatus:'passed'},{retry:0,status:'passed',attachments:[{name:'9l.ios-runtime',contentType,body:Buffer.from(body)}]});
      reporter.onEnd({status:'passed'});
      return fs.readFileSync(events,'utf8').trim().split('\n').map(JSON.parse);
    };
    const frames=run('ios:finance',JSON.stringify(runtime));
    assert.equal(frames[0].type,'ios_runtime');assert.deepEqual(frames[0].iosRuntime,runtime);
    for (const [target,body,type] of [
      ['android:finance',JSON.stringify(runtime)],['web:finance',JSON.stringify(runtime)],
      ['ios:finance','{'],['ios:finance',JSON.stringify({...runtime,screen:'private'})],
      ['ios:finance',JSON.stringify(runtime),'application/json'],['ios:finance','x'.repeat(2049)],
    ]) assert.equal(run(target,body,type)[0].type,'engine_error');
  } finally {
    for(const key of keys) { if(saved[key]===undefined) delete process.env[key];else process.env[key]=saved[key]; }
    fs.rmSync(dir,{recursive:true,force:true});
  }
});

test('owned XCTest runtime requires an exact protocol and digest, with no Appium attribution', () => {
  const {appium, xcuitest, ...common} = runtime;
  const native = {...common, deviceProtocol:'9l.device/1', agentSHA256:'c'.repeat(64)};
  assert.equal(validIOSRuntime(native), true);
  for (const changes of [{appium}, {xcuitest}, {deviceProtocol:'9l.device/2'}, {agentSHA256:'bad'}, {agentSHA256:null}]) {
    assert.equal(validIOSRuntime({...native, ...changes}), false);
  }
});

test('a stopped native launch requires the live state and exact executable after reinstall', async () => {
  const {iosStoppedLaunch} = require('../dist/ios');
  const bundle = runtime.bundleId, executable = '/sim/current/App.app/My Finance';
  const launch = bundle + ': 1234';
  const check = row => iosStoppedLaunch(launch, bundle, executable, async pid => {
    assert.equal(pid, '1234');
    return row;
  });
  assert.equal(await check('TN   ' + executable), true);
  for (const row of ['S    ' + executable, 'T    /sim/previous/App.app/My Finance',
    'T    /sim/current/App.app/Helper', 'T    ' + executable + '\nT    ' + executable, '']) {
    assert.equal(await check(row), false);
  }
  assert.equal(await iosStoppedLaunch(launch, bundle, executable, async () => { throw Error('exited'); }), false);
  let inspected = 0;
  for (const reply of ['', 'other.app: 1234', bundle + ': 0', launch + ' 2', launch + '\n' + launch]) {
    assert.equal(await iosStoppedLaunch(reply, bundle, executable, async () => { inspected++; return 'T  ' + executable; }), false);
  }
  assert.equal(inspected, 0);
});

test('native iOS requires local agent products and exposes only supported actions', async () => {
  const {nativeIOSTargetDriver, iosTargetDriver} = require('../dist/ios');
  const {appSHA256, bundleId, runtime: os, deviceType} = runtime;
  const options = {appId:'finance', app:'Finance.app', appSHA256, bundleId, runtime:os, deviceType, agentProducts:path.resolve('Products')};
  for (const changes of [{agentProducts:undefined}, {agentProducts:'relative'}, {wdaProducts:path.resolve('wda')},
    {toolsRoot:path.resolve('tools')}, {biometrics:{enrolled:true}}, {appTree:'flutter'},
    {templateUDID:null}, {templateUDID:'booted'}, {templateUDID:'../data'}, {templateUDID:[]}]) {
    assert.throws(() => nativeIOSTargetDriver({...options, ...changes}), /invalid_options/);
  }
  assert.throws(() => iosTargetDriver(options), /invalid_options/);
  assert.throws(() => iosTargetDriver({templateUDID:'booted'}), /invalid_options/);
  const driver = nativeIOSTargetDriver(options);
  assert.equal(typeof driver.keyboardShown, 'function');
  assert.equal(typeof driver.answerAlert, 'function');
  assert.equal(driver.hideKeyboard, undefined);
  assert.equal(typeof driver.terminate, 'function');
  assert.equal(typeof driver.activate, 'function');
  assert.equal(driver.setup(), undefined);
  const opening = driver.open({signal: AbortSignal.abort(), deadlineMs: Date.now() + 1000});
  assert.deepEqual(driver.setup(), {stage: 'open', phase: 'tools', classification: 'unknown', reason: 'device-state-unknown'});
  await assert.rejects(opening, error => error.record?.phase === 'tools');
  await driver.close();
});

test('a failed restart names launch failure, exit, background, missing frame or an unavailable observer', () => {
  const {iosRestartFailure} = require('../dist/ios');
  const live = ['running', 'blocked', 'busy'];
  for (const reply of ['missing', 'expired', undefined]) {
    assert.equal(iosRestartFailure(false, reply, 'gone', 'running'), 'launch_failed');
    assert.equal(iosRestartFailure(true, reply, 'gone'), 'exited');
    assert.equal(iosRestartFailure(true, reply, 'stopped'), 'stopped');
  }
  // The app is gone after terminate() whether or not anyone launched it.
  assert.equal(iosRestartFailure(false, undefined, 'gone', 'stopped'), 'observer_unavailable');
  assert.equal(iosRestartFailure(false, undefined, 'gone', 'gone'), 'observer_unavailable');
  assert.equal(iosRestartFailure(false, undefined, 'gone', 'unread'), 'unknown');
  for (const process of live) {
    assert.equal(iosRestartFailure(false, 'missing', process), 'background');
    assert.equal(iosRestartFailure(true, 'missing', process), 'background');
    assert.equal(iosRestartFailure(true, 'expired', process), 'no_frame');
    assert.equal(iosRestartFailure(false, 'changed', process), 'unknown');
    assert.equal(iosRestartFailure(true, 'changed', process), 'unknown');
    // Without an answer, a live process says nothing about the foreground.
    assert.equal(iosRestartFailure(false, undefined, process), 'observer_unavailable');
    assert.equal(iosRestartFailure(true, undefined, process), 'observer_unavailable');
  }
  assert.equal(iosRestartFailure(true, undefined, 'unread'), 'observer_unavailable');
  assert.equal(iosRestartFailure(true, 'expired', 'unread'), 'unknown');
});

test('the supported iOS restart activates through XCTest, waits for a frame and diagnoses within the original deadline', async () => {
  const {iosRestart} = require('../dist/ios');
  const {DeviceReplyError, DeviceDisconnectedError} = require('../dist/device-protocol');
  const run = async ({activate, viewport, process = 'running', observer = 'running', probeMs = 0, budget = 4000, signal = new AbortController().signal}) => {
    const calls = [], probes = [], observed = [];
    const deadlineMs = Date.now() + budget;
    const agent = {async call(ctx, op) {
      calls.push({op, deadlineMs: ctx.deadlineMs, at: Date.now()});
      const step = op === 'activate' ? activate : op === 'viewport' ? viewport : () => { throw Error('unexpected ' + op); };
      return step ? step(ctx) : (op === 'viewport' ? ['390', '844'] : []);
    }};
    const appProcess = async ctx => {
      probes.push(ctx.deadlineMs);
      if (probeMs) await new Promise(resolve => setTimeout(resolve, probeMs));
      return process;
    };
    let error;
    try { await iosRestart(() => agent, appProcess, async ctx => { observed.push(ctx.deadlineMs); return observer; }, {signal, deadlineMs}); } catch (e) { error = e; }
    return {calls, probes, observed, error, deadlineMs, finished: Date.now()};
  };
  const reply = code => () => { throw new DeviceReplyError(code); };
  const closed = () => { throw new DeviceDisconnectedError('connection_closed'); };

  // The real channel closes itself when the wait runs out.
  const silent = ctx => new Promise((_, reject) => setTimeout(() => reject(new DeviceDisconnectedError('connection_closed')), ctx.deadlineMs - Date.now()));

  // A delayed first frame is waited for; the agent reads no screen content
  // and nothing here asserts one. The waits keep a share for the diagnosis.
  const ok = await run({viewport: async () => { await new Promise(r => setTimeout(r, 50)); return ['390', '844']; }});
  assert.equal(ok.error, undefined);
  assert.deepEqual(ok.calls.map(call => call.op), ['activate', 'viewport']);
  // The reserve is a quarter of the time left when the restart starts, which
  // is no later than the first call; time already spent on a slow runner
  // shrinks it, so the bound is read from that call, not the full budget.
  const reserved = Math.floor((ok.deadlineMs - ok.calls[0].at) / 4);
  assert.ok(reserved >= 900, 'the 4 s budget keeps about a quarter for the diagnosis');
  for (const call of ok.calls) assert.ok(call.deadlineMs <= ok.deadlineMs - reserved);
  assert.deepEqual(ok.probes, []);

  for (const [name, faults, expected, observed = 0] of [
    ['launch failed', {activate: reply('missing'), process: 'gone'}, 'launch_failed'],
    ['live background process', {activate: reply('missing'), process: 'running'}, 'background'],
    ['exit after foreground', {viewport: reply('expired'), process: 'gone'}, 'exited'],
    ['foreground without a frame', {viewport: reply('expired'), process: 'busy'}, 'no_frame'],
    ['suspended process', {viewport: reply('missing'), process: 'stopped'}, 'stopped'],
    ['observer closed, live process', {activate: closed, process: 'running'}, 'observer_unavailable'],
    ['observer closed, no process', {activate: closed, process: 'gone'}, 'observer_unavailable', 0],
    ['launch still pending in a live observer', {activate: silent, process: 'gone', budget: 1200}, 'launch_failed', 1],
    ['frozen observer, app never launched', {activate: silent, process: 'gone', observer: 'stopped', budget: 1200}, 'observer_unavailable', 1],
    ['silent observer that cannot be read', {activate: silent, process: 'gone', observer: 'unread', budget: 1200}, 'unknown', 1],
    ['silent observer after the foreground', {viewport: silent, process: 'gone', budget: 1200}, 'exited', 0],
    ['observer closed, unread process', {viewport: closed, process: 'unread'}, 'observer_unavailable'],
  ]) {
    const result = await run(faults);
    assert.match(result.error?.message ?? '', new RegExp(`^9lives iOS: restart_${expected}$`), name);
    assert.ok(result.error.cause, name);
    assert.equal(result.probes.length, 1, name);
    assert.ok(result.probes[0] <= result.deadlineMs - 100, name);
    assert.ok(result.finished <= result.deadlineMs, name);
    assert.equal(result.observed.length, observed, name);
    // Never a second activation or a relaunch outside XCTest.
    assert.equal(result.calls.filter(call => call.op === 'activate').length, 1, name);
  }

  // Immediate activation failures must not hand the unused launch time to
  // the sampler. Check the actual deadline it receives without sleeping.
  for (const [budget, limit] of [[60_000, 5000], [4000, 1000]]) {
    const early = await run({activate: reply('missing'), budget});
    assert.equal(early.probes.length, 1);
    assert.ok(early.probes[0] <= early.finished + limit, 'diagnostic exceeded its reserved share');
  }

  // A process read that outlives its share is unread, still inside the deadline.
  const slow = await run({activate: reply('missing'), process: 'running', probeMs: 5000, budget: 1200});
  assert.match(slow.error.message, /restart_unknown$/);
  assert.ok(slow.finished <= slow.deadlineMs + 50);

  // Cancellation and a bound too short for a diagnosis keep the original error.
  const aborted = new AbortController(); aborted.abort();
  const canceled = await run({activate: reply('missing'), signal: aborted.signal});
  assert.ok(canceled.error instanceof DeviceReplyError);
  assert.deepEqual(canceled.probes, []);
  const short = await run({activate: reply('missing'), budget: 600});
  assert.ok(short.error instanceof DeviceReplyError);
  assert.deepEqual(short.probes, []);
});
