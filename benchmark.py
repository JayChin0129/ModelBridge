"""Explicit opt-in. Sends ONLY generated fixtures to DeepSeek. Never executes model output."""
import json, pathlib, subprocess, tempfile, os, sys, time, hashlib
root=pathlib.Path(__file__).resolve().parent
if sys.argv[1:] != ['--live']:
    raise SystemExit('Pass --live to run paid synthetic trials.')
exe=root/'release/v0.7/modelbridge.exe'
cases=[
 ('large','Change only function price to return n * 2 instead of n + 2. Locate by name.',{'big.js':''.join(f'const item{i} = {i};\n' for i in range(220))+'function price(n) { return n + 2; }\n'}),
 ('react','Add French title Réglages when lang is fr. Preserve all else.',{'Settings.cjs':"const React = require('react');\nmodule.exports = lang => React.createElement('h1', null, lang === 'zh' ? '设置' : 'Settings');\n"}),
 ('bug','Correct subtraction to addition in add.',{'add.js':'exports.add = (a,b) => a-b;\n'}),
 ('test','Create test.cjs using node:test and node:assert/strict. Test 2+3=5 using require("./sum.cjs").sum. Do not edit sum.cjs.',{'sum.cjs':'exports.sum = (a,b) => a+b;\n','test.cjs':None}),
 ('multi','Change the label string alpha to beta in each file. No other changes.',{'a.js':"exports.a = 'alpha';\n",'b.js':"exports.b = 'alpha';\n"})]
with tempfile.TemporaryDirectory(dir=root,prefix='bench-') as t:
    work=pathlib.Path(t)/'Demo'
    work.mkdir()
    env=dict(os.environ,LOCALAPPDATA=t)
    subprocess.run([exe,'config',work],env=env,check=True,stdout=subprocess.DEVNULL)
    p=subprocess.Popen([exe,'serve'],env=env,cwd=work,stdin=subprocess.PIPE,stdout=subprocess.PIPE,text=True,encoding='utf8')
    def rpc(i,m,a):
        x=dict(jsonrpc='2.0',method=m,params=a)
        if i:x.update(id=i)
        print(json.dumps(x),file=p.stdin,flush=True)
        if i:return json.loads(p.stdout.readline())['result']
    def call(m,a):
        r=rpc(2,'tools/call',dict(name='deepseek_'+m,arguments=a))
        return json.loads(r['content'][0]['text'])
    try:
        rpc(1,'initialize',dict(protocolVersion='2025-06-18',capabilities={},clientInfo=dict(name='bench',version='1')))
        rpc(None,'notifications/initialized',{})
        with (root/'release'/f'benchmark-{time.time_ns()}.jsonl').open('x',encoding='utf8') as log:
            for name,goal,files in cases:
                for k,b in files.items():
                    if b is not None:(work/k).write_bytes(b.encode())
                a=dict(id=name,workspace=str(work),task=goal,read_files=list(files),write_files=[x for x in files if x!='sum.cjs'],acceptance=['Minimal working change. Preserve unrelated lines.'],timeout_seconds=80)
                r=call('code',a)
                while r.get('State') in ['queued','running']:
                    time.sleep(.6)
                    r=call('status',dict(id=name))
                if 'State' not in r: raise ValueError(r)
                d=call('diff',dict(id=name))['diff']
                assert all((work/k).read_bytes()==b.encode() if b is not None else not (work/k).exists() for k,b in files.items())
                r.pop('Summary',None)
                print(json.dumps(r),file=log,flush=True)
                print(name,r['State'],r['Input'],r['Output'],ascii(d[:850]),flush=True)
                if r.get('Error','').startswith('api_http'):break
    finally:
        p.stdin.close()
        p.wait(10)
