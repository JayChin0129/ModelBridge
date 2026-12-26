"""Offline stdio smoke test with a private temporary profile."""
import json, os, pathlib, subprocess, tempfile
base = pathlib.Path(__file__).resolve().parent
with tempfile.TemporaryDirectory(dir=base) as tmp:
    env = dict(os.environ, LOCALAPPDATA=tmp, CODEX_HOME=tmp)
    exe = str(base / 'release/v0.7/modelbridge.exe')
    demo=pathlib.Path(tmp)/'demo'
    demo.mkdir()
    subprocess.run([exe, 'config', str(demo)], env=env, check=True)
    p = subprocess.Popen([exe, 'serve'], env=env, stdin=subprocess.PIPE,
                         stdout=subprocess.PIPE, text=True, encoding='utf-8')
    def rpc(i, method, params):
        msg = dict(jsonrpc='2.0', method=method, params=params)
        if i:
            msg['id'] = i
        print(json.dumps(msg), file=p.stdin, flush=True)
        if i:
            response = json.loads(p.stdout.readline())
            assert response['id'] == i, response
            return response['result']
    try:
        print(rpc(1, 'initialize', dict(protocolVersion='2025-06-18', capabilities={},
              clientInfo=dict(name='test', version='1')))['serverInfo'])
        rpc(None, 'notifications/initialized', {})
        names = sorted(x['name'] for x in rpc(2, 'tools/list', {})['tools'])
        assert {'deepseek_continue','deepseek_ask'} <= set(names) and len(names) == 15 and 'deepseek_delegate' in names, names
        print(names)
        assert not rpc(3, 'tools/call', dict(name='deepseek_stats', arguments={})).get('isError')
        bad = dict(id='bad', task='read', workspace=str(demo), read_files=['../bad'],
                   write_files=[], acceptance=['inspect'], timeout_seconds=30)
        assert rpc(4, 'tools/call', dict(name='deepseek_review', arguments=bad))['isError']
        bad['read_files'] = ['linked/visible.txt']
        # Create the Junction inside the disposable project, using a separate profile.
        link = pathlib.Path(tmp)/'project'/'linked'
        link.parent.mkdir()
        target = pathlib.Path(tmp)/'outside'
        target.mkdir()
        (target/'visible.txt').write_text('fixture')
        subprocess.run(['powershell.exe','-NoProfile','-Command',
            'New-Item -ItemType Junction -Path $env:MBLINK -Target $env:MBTARGET | Out-Null'],
            env=dict(env,MBLINK=str(link),MBTARGET=str(target)),check=True)
        assert link.is_dir()
        subprocess.run([exe,'project','add',str(link.parent)],env=env,check=True)
        bad['workspace'] = str(link.parent)
        q = subprocess.Popen([exe, 'serve'], env=env, stdin=subprocess.PIPE,
                         stdout=subprocess.PIPE, text=True, encoding='utf-8')
        original, p = p, q
        try:
            rpc(5,'initialize',dict(protocolVersion='2025-06-18',capabilities={},clientInfo=dict(name='test',version='1')))
            rpc(None, 'notifications/initialized', {})
            reply=rpc(6,'tools/call',dict(name='deepseek_review',arguments=bad))
            assert 'scope_or_input_denied' in str(reply), reply
            print('junction denied')
        finally:
            q.stdin.close()
            p = original
            assert q.wait(5)==0
            link.rmdir()
    finally:
        p.stdin.close()
        assert p.wait(5) == 0
