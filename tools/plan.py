#!/usr/bin/env python3
"""Offline task planner. Reads local files. Only 'accept' writes one evidence receipt."""
import argparse, csv, json, re, subprocess, sys
from pathlib import Path
from datetime import datetime, timezone
ROOT=Path(__file__).resolve().parents[1]
def load(path):
    return json.loads((ROOT/path).read_text(encoding='utf-8'))
def require(cond,msg):
    if not cond: raise ValueError(msg)
def git(*args):
    proc=subprocess.run(['git',*args],cwd=ROOT,text=True,capture_output=True)
    require(proc.returncode==0,'Git 核验失败 '+ ' '.join(args[:2])+' '+proc.stderr.strip()[:200])
    return proc.stdout.strip()
def inspect():
    arr=load('tasks/index.json')
    cards={t['id']:t for t in arr}
    require(len(cards)==len(arr),'任务号重复')
    with (ROOT/'tests/acceptance.csv').open(encoding='utf-8-sig',newline='') as fh:
        cases=list(csv.DictReader(fh))
    ids={r['id']:r for r in cases}
    require(len(ids)==len(cases),'验收号重复')
    visited=set()
    for i,t in cards.items():
        require(re.fullmatch(r'G\d{2}',i) and i not in visited,'非法任务号')
        require(set(t['deps'])<=visited,'前置必须存在且位于前方，检查循环依赖 '+i)
        visited.add(i)
        card=(ROOT/('tasks/'+i+'.md')).read_text(encoding='utf-8')
        require(t['cmd'] in card and t['scope'] in card and t['name'] in card,'任务文档与索引不同步 '+i)
        for ref in t['doc'].split():
            require((ROOT/f'docs/{ref}.md').is_file(),'缺少 '+ref)
        require(t['cases'] and t['cases']==[r['id'] for r in cases if r['task']==i],'验收映射不一致 '+i)
        for key in t['cases']:
            require(all(x in card for x in [key,ids[key]['scenario'],ids[key]['expected']]),'用例内容不匹配 '+key)
    require(all(r['task'] in cards for r in cases),'有未绑定用例')
    for name in ('AGENTS.md','templates/report.md','prompts/review.md','contracts/ledger.sql','contracts/openapi.yaml'):
        require((ROOT/name).stat().st_size>0,'缺少 '+name)
    policy=load('examples/policy.json')
    require(abs(sum(policy['score']['weights'].values())-1)<1e-9,'权重不为 1')
    require(policy['environment']=='test-only' and not policy['http3']['early_data'],'测试策略边界缺失')
    accepted={}
    for i in cards:
        receipt=ROOT/f'progress/{i}.json'
        if receipt.exists():
            data=load(receipt)
            sha=data['commit']
            require(data['id']==i and re.fullmatch(r'[0-9a-f]{40,64}',sha),'验收记录无效 '+i)
            require(set(cards[i]['deps'])<=set(accepted),i+' 缺少前置验收')
            git('merge-base','--is-ancestor',sha,'HEAD')
            report=git('show',sha+':reports/'+i+'.md')
            require(all(c in report for c in cards[i]['cases']),'报告缺少验收编号 '+i)
            accepted[i]=sha
    return cards,accepted,len(ids)
def main():
    ap=argparse.ArgumentParser(description='Codex 任务依赖、提示词和本地验收记录')
    ap.add_argument('action',choices=['check','status','prompt','preview','review','accept'])
    ap.add_argument('task',nargs='?')
    ap.add_argument('--commit',help='已整合代码和报告的提交哈希，或 HEAD')
    ap.add_argument('--reviewer',help='验收人或角色，不要填写密钥')
    a=ap.parse_args()
    cards,done,n=inspect()
    if a.action=='check':
        print(f'计划一致性通过。{len(cards)} 张卡，{n} 个场景，{len(done)} 项人工验收。未运行网关测试。')
        return
    if a.action=='status':
        for i,t in cards.items():
            dep=[v for v in t['deps'] if v not in done]
            state='已验收' if i in done else ('等待 '+' '.join(dep) if dep else '可开始')
            print(i,t['phase'],state,'·',t['name'])
        return
    i=a.task
    require(i in cards,'请指定有效任务号，例如 G01')
    t=cards[i]
    if a.action=='review':
        print((ROOT/'prompts/review.md').read_text(encoding='utf-8').replace('{ID}',i))
        return
    if a.action=='preview':
        print('仅供评审，未检查执行前置。')
        print((ROOT/f'tasks/{i}.md').read_text(encoding='utf-8'))
        return
    require(i not in done,'任务已验收。复核请使用 review')
    missing=[k for k in t['deps'] if k not in done]
    require(not missing,'尚未验收 '+', '.join(missing))
    if a.action=='prompt':
        print((ROOT/f'tasks/{i}.md').read_text(encoding='utf-8'))
        return
    require(a.commit and re.fullmatch(r'HEAD|[a-fA-F0-9]{7,64}',a.commit) and a.reviewer and a.reviewer.strip(),'accept 需要 --commit 和 --reviewer')
    require(Path(git('rev-parse','--show-toplevel')).resolve()==ROOT,'套件必须放在仓库根目录')
    sha=git('rev-parse','--verify',a.commit+'^{commit}')
    git('merge-base','--is-ancestor',sha,'HEAD')
    for dep in t['deps']:git('merge-base','--is-ancestor',done[dep],sha)
    report=git('show',sha+':reports/'+i+'.md')
    require(all(c in report for c in t['cases']),'报告需逐项写入用例编号')
    receipt=ROOT/'progress'/f'{i}.json'
    receipt.parent.mkdir(exist_ok=True)
    with receipt.open('x',encoding='utf-8') as f:
        json.dump({'id':i,'commit':sha,'reviewer':a.reviewer.strip(),'time':datetime.now(timezone.utc).isoformat()},f,ensure_ascii=False,indent=2)
        f.write('\n')
    print('已记录人工决定，未自动判断测试结果。请将 progress/'+i+'.json 纳入集成基线。')
if __name__=='__main__':
    try: main()
    except (OSError,KeyError,ValueError,TypeError) as e:
        print('无法继续：'+str(e),file=sys.stderr)
        sys.exit(2)
