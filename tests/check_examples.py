"""Check arithmetic examples, not gateway behavior. Python standard library."""
import json
from decimal import Decimal as D
from pathlib import Path
def require(condition):
    if not condition: raise ValueError("设计示例与策略不一致")
cfg=json.loads((Path(__file__).resolve().parents[1]/"examples/policy.json").read_text(),parse_float=D)
price=cfg['price_books'][0]
def amount(a,b):
    return (a*price['input_nanos_per_million']+b*price['output_nanos_per_million']+999999)//1000000
require(amount(2000,500)==8000000)
require(amount(1900,200)==5400000)
require(12000000//amount(2000,500)==1)
w=cfg['score']['weights']
def score(*x):
    return sum(w[k]*D(str(v)) for k,v in zip(('price','ttft','risk','load'),x))
require(score(.5,.8,.1,.6)==D('.52'))
require(score(.8,.3,.05,.4)==D('.46'))
held=spent=0
for change,cost in [(4,0),(-4,2),(8,0),(6,0),(-6,0),(7,0),(-7,5),(-8,6),(9,0),(0,0),(-9,4)]:
    held+=change
    spent+=cost
    require(0<=held and 0<=spent and held+spent<=25)
require((held,spent,25-held-spent)==(0,17,8))
require(200*8*64/1024==100)
require(200*D('1.1')*3==660)
print('计价、排序、任务与容量算例通过。未运行网关。')
