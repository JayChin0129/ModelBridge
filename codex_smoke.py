"""Only creates and operates on isolated temporary profiles."""
import pathlib, os, json, subprocess, tempfile, shutil, queue, threading, time, sys
base=pathlib.Path(__file__).resolve().parent
from contextlib import contextmanager
@contextmanager
def profile_dir():
    d=pathlib.Path(tempfile.mkdtemp(prefix='中文 路径',dir=base)).resolve()
    assert d.parent==base and d.name.startswith('中文 路径')
    try:
        yield d
    finally:
        # Codex package sync may hold a lock briefly after stdio closes.
        for i in range(30):
            try:
                def readonly(fn,path,exc):
                    file=pathlib.Path(path)
                    if (fn is os.unlink and file.resolve().is_relative_to(d)
                            and file.is_file() and not os.access(file,os.W_OK)):
                        file.chmod(0o600)
                        fn(path)
                    else:
                        raise exc[1]
                shutil.rmtree(d,onerror=readonly)
                break
            except OSError:
                if not d.exists():break
                if i==29:raise
                time.sleep(1)
with profile_dir() as tmp:
    root=pathlib.Path(tmp)
    exe=root/'modelbridge.exe'
    shutil.copy2(base/'release/v0.7/modelbridge.exe',exe)
    cli=next((pathlib.Path(os.environ['APPDATA'])/'npm/node_modules/@openai/codex').rglob('codex.exe'))
    profile=root/'profile'
    profile.mkdir()
    config=profile/'config.toml'
    config.write_text('[mcp_servers.other]\nenabled = false\ncommand = "other.exe"\n',encoding='utf8')
    env=dict(os.environ,CODEX_HOME=str(profile),LOCALAPPDATA=str(tmp))
    def run(*args,yes=False):
        return subprocess.run([exe,*args],input='YES\n' if yes else 'NO\n',env=env,cwd=root,encoding='utf8',capture_output=True,timeout=25)
    def check(*args,yes=False):
        r=run(*args,yes=yes)
        assert r.returncode==0,(r.stdout,r.stderr)
        return r.stdout
    project=root/'研究 项目'
    project.mkdir()
    check('project','add',project)
    check('lean','on')
    (project/'src').mkdir()
    (project/'src/demo.js').write_text('function previewFixture(){}',encoding='utf8')
    check('project','discover',project.name,'src')
    assert run('install').returncode and 'modelbridge' not in config.read_text(encoding='utf8')
    print(check('install',yes=True))
    assert 'registered' in check('install')
    assert list(profile.glob('config.toml.*.bak'))
    assert json.loads(check('doctor','--offline'))['local_stdio']
    assert 'other.exe' in config.read_text(encoding='utf8')
    p=subprocess.Popen([cli,'app-server'],cwd=base,env=env,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,encoding='utf8')
    q=queue.Queue()
    def read():
        for line in p.stdout:q.put(json.loads(line))
    threading.Thread(target=read,daemon=True).start()
    def rpc(n,method,params):
        req=dict(method=method,params=params)
        if n:req['id']=n
        print(json.dumps(req),file=p.stdin,flush=True)
        while n:
            res=q.get(timeout=30)
            if res.get('id')==n:
                if 'error' in res:raise ValueError(res['error'])
                return res['result']
    try:
        rpc(1,'initialize',dict(clientInfo=dict(name='local_test',title='Local',version='1'),capabilities=dict(experimentalApi=True)))
        rpc(None,'initialized',{})
        tid=rpc(2,'thread/start',dict(cwd=str(project),ephemeral=True))['thread']['id']
        servers=rpc(3,'mcpServerStatus/list',dict(threadId=tid))['data']
        names=next(s['tools'] for s in servers if s['name']=='modelbridge')
        assert len(names)==8 and 'deepseek_ask' in names and 'deepseek_delegate' in names,names.keys()
        print('Codex discovered',len(names),'tools')
        reply=rpc(4,'mcpServer/tool/call',dict(threadId=tid,server='modelbridge',tool='deepseek_stats',arguments={}))
        assert 'known_input' in str(reply),list(reply)
        print('Codex invoked deepseek_stats')
        preview=rpc(40,'mcpServer/tool/call',dict(threadId=tid,server='modelbridge',tool='deepseek_delegate',arguments=dict(
            project=project.name,task='Find previewFixture',preview_only=True,scope='src',find=['previewFixture'])))
        local=json.loads(preview['content'][0]['text'])
        assert local['State']=='local_candidates' and local['Files']==['src/demo.js'] and local['Calls']==0,local
        print('Codex invoked deepseek_delegate (local preview, zero API calls)')
        if sys.argv[1:]==['--live']:
            demo=project/'math.js'
            demo.write_text('exports.double = n => n + 2;\n',encoding='utf8')
            def tool(i,name,args):
                res=rpc(i,'mcpServer/tool/call',dict(threadId=tid,server='modelbridge',tool='deepseek_'+name,arguments=args))
                return json.loads(res['content'][0]['text'])
            task=tool(5,'delegate',dict(task='Change double to multiply n by 2 using n * 2.',files=['math.js']))
            if task.get('error')=='specify_authorized_project':
                print('explicit project required')
                task=tool(6,'delegate',dict(project=project.name,task='Change double to multiply n by 2 using n * 2.',files=['math.js']))
            print('delegate',task.get('State'),task.get('error'))
            tidarg={'id':task['ID']}
            for i in range(7,52):
                time.sleep(1)
                r=tool(i,'status',tidarg)
                if r['State'] not in ['running','queued']:break
            print('end-to-end',r['State'],r['Calls'],r['Input'],r['Output'],r['Hits'],r['EstimatedUSD'])
            assert r['State']=='generated' and 'n * 2' in tool(52,'diff',tidarg)['diff']
            assert 'n + 2' in demo.read_text()
    finally:
        p.stdin.close()
        try:p.wait(6)
        except subprocess.TimeoutExpired:p.kill();p.wait()
        time.sleep(2)
        print(check('uninstall',yes=True))
        assert 'other.exe' in config.read_text(encoding='utf8') and 'modelbridge' not in config.read_text(encoding='utf8')
