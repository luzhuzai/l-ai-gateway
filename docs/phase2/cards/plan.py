#!/usr/bin/env python3
"""Read-only planner, Python 3.9+. Never runs code in the target repository."""
import argparse, csv, json, sys
from pathlib import Path
root=Path(__file__).resolve().parent

def check(yes,msg):
    if not yes: raise ValueError(msg)

def load():
    arr=json.loads((root/'index.json').read_text(encoding='utf8'))
    with (root/'acceptance.csv').open(encoding='utf-8-sig',newline='') as f:
        cases=list(csv.DictReader(f))
    check([r['id'] for r in arr]==['G'+str(i) for i in range(21,49)],'任务编号缺失、乱序或重复')
    check([r['id'] for r in cases]==['V'+str(i) for i in range(58,142)],'场景编号缺失、乱序或重复')
    idx=(root/'README.md').read_text(encoding='utf8')
    linked={}
    for r in arr:
        n=r['id']; deps=r['deps']
        check(len(set(deps))==len(deps) and all(d in linked for d in deps),n+' 前置不存在、重复或存在循环')
        linked[n]=set(deps)
        for p in deps:linked[n].update(linked[p])
        text=(root/(n+'.md')).read_text(encoding='utf8')
        check('('+n+'.md)' in idx and r['title'] in idx,n+' 导航缺失')
        check(all(x in text for x in [r['title'],r['cmd'],r['scope'],'、'.join(deps)]+r['plan']),n+' 索引与任务内容不一致')
        check(len(r['cases'])==3 and [c for c in cases if c['task']==n]==r['cases'],n+' 场景映射不一致')
        check(all(v and v in text for c in r['cases'] for v in c.values()),n+' 场景内容不一致')
        r['text']=text
    check(linked['G48']==set(linked)-{'G48'},'存在未进入最终验收的任务')
    return {r['id']:r for r in arr}

def main():
    ap=argparse.ArgumentParser(description='二期只读计划与独立复验提示')
    ap.add_argument('action',choices=['check','status','prompt','preview','review'])
    ap.add_argument('id',nargs='?')
    ap.add_argument('--done',default='',help='负责人已确认的完整前置集合，逗号分隔，仅本次生效')
    a=ap.parse_args()
    cards=load()
    done={k.strip() for k in a.done.split(',') if k.strip()}
    check(done<=set(cards),'未知已确认卡')
    for k in sorted(done):
        check(set(cards[k]['deps'])<=done,k+' 的前置集合不完整')
    if a.action=='check':
        print('计划校验通过。28 张任务卡，84 个场景。未运行产品测试，未变更验收。')
        return
    if a.action=='status':
        for k,r in cards.items():
            missing=[v for v in r['deps'] if v not in done]
            print(k, '已声明确认' if k in done else '等待 '+' '.join(missing) if missing else '可领取',r['title'])
        return
    k=a.id
    check(k in cards,'请选择 G21 至 G48')
    r=cards[k]
    if a.action=='review':
        print(f"请作为独立评审者，只读复核 {k}《{r['title']}》。读取仓库 AGENTS.md、二期契约、实际集成补丁与 reports/{k}.md 最新修订。核对存量未跟踪改动和各前置证据。禁止修改代码、写文件、执行 accept、真实付费、真实模型调用或容量验证。隔离副本可执行已有测试，不连接生产。")
        print('逐项独立验证下列断言，追查跨租户、重复发送、资金重复扣减和语义兼容。按级别列出可复现路径、具体位置、影响和建议。区分模型回环、支付签名模拟、官方沙箱、未核实。按项输出 PASS、BLOCK 或 NEED_EVIDENCE，说明缺口，禁止代替负责人验收。')
        for c in r['cases']: print(c['id'],c['scenario'],'→',c['expected'])
        print('核对以下命令的执行证据和跳过项。\n'+r['cmd'])
        return
    if a.action=='preview':
        print('仅查看任务定义，未确认前置，不执行。')
    else:
        missing=[x for x in r['deps'] if x not in done]
        check(not missing,'等待前置 '+','.join(missing)+'。只读查看请用 preview。')
        check(k not in done,'本次已声明该任务完成，建议使用 review。')
    print(r['text'])

if __name__=='__main__':
    try:main()
    except (OSError,ValueError,KeyError,TypeError) as exc:
        print('错误：'+str(exc),file=sys.stderr)
        sys.exit(2)
