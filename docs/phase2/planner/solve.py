"""Offline illustration only: continuous plan, followed by integer verification.
Requires Python 3.10+ and scipy >= 1.11. No production inputs or network.
"""
import argparse, json, math
from pathlib import Path
import numpy as np
from scipy.optimize import linprog

def valid(x):
    if not isinstance(x,(int,float)) or not math.isfinite(x) or x<0:
        raise ValueError(f'invalid non-negative number {x}')
    return x

def plan(cfg, integer=False):
    ps,ds=cfg['providers'],cfg['classes']
    edges=[(k,p) for k,d in ds.items() for p in d['routes'] if p in ps and d['routes'][p].get('allowed',True)]
    if not edges: return {'state':'NO_PLAN'}
    gain=[]; eq=[]; b=[]; ub=[]; caps=[]; names=[]
    for k,p in edges:
        d=ds[k]; r=d['routes'][p]
        if valid(r['breach'])>1: raise ValueError('breach is not a probability')
        gain.append(valid(d['net_revenue'])-valid(r['variable_cost']))
    for k,d in ds.items():
        eq.append([int(k==a) for a,p in edges]); b.append(valid(d['demand']))
        if valid(d['max_breach'])>1: raise ValueError('invalid SLO')
        ub.append([d['routes'][p]['breach'] if a==k else 0 for a,p in edges])
        caps.append(b[-1]*d['max_breach']); names.append(k+'.breaches')
    for p,v in ps.items():
        for cap,metric in [('rpm',None),('tpm','tokens'),('slot_seconds','seconds')]:
            row=[(valid(ds[k]['routes'][p][metric]) if metric else 1) if i==p else 0 for k,i in edges]
            ub.append(row);caps.append(valid(v[cap]));names.append(p+'.'+cap)
    z=linprog(-np.array(gain), A_ub=ub,b_ub=caps,A_eq=eq,b_eq=b,bounds=(0,None),
              method='highs',integrality=1 if integer else None,options={'time_limit':3.0})
    if not z.success: return {'state':'NO_PLAN','reason':z.message}
    x=np.rint(z.x) if integer else z.x
    if (np.max(np.abs(np.array(eq)@x-b))>1e-6 or np.max(np.array(ub)@x-caps)>1e-6
        or min(x)<-1e-6): raise ValueError('invalid result')
    flows={k:{p:round(float(x[i]),6) for i,(a,p) in enumerate(edges) if k==a} for k in ds}
    ret={'state':'OK','integer':integer,'requests':flows,
         'expected_cny':round(float(np.dot(x,gain)),8),
         'breach':{k:(round(float(np.dot(ub[i],x)/b[i]),8) if b[i] else None) for i,k in enumerate(ds)},
         'slack':{n:round(float(v),7) for n,v in zip(names,caps-np.array(ub)@x)}}
    if not integer:
        ret['local_capacity_value']={n:round(-float(v),8) for n,v in zip(names,z.ineqlin.marginals)}
    return ret

if __name__=='__main__':
    ap=argparse.ArgumentParser()
    ap.add_argument('file',nargs='?',type=Path,default=Path(__file__).with_name('example.json'))
    ap.add_argument('--integer',action='store_true')
    args=ap.parse_args()
    print(json.dumps(plan(json.loads(args.file.read_text(encoding='utf8')),args.integer),ensure_ascii=False,indent=2))
