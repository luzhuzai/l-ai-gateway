"""Draft consistency check, not a replacement for an OpenAPI validator."""
from pathlib import Path
import json, re, sys
import yaml
from jsonschema import Draft202012Validator

root=Path(__file__).resolve().parent
api=yaml.safe_load((root/'phase2-openapi.yaml').read_text(encoding='utf8'))
assert api['openapi']=='3.1.0'
def getref(node):
    if '$ref' not in node:
        return node
    assert node['$ref'].startswith('#/')
    cur=api
    for name in node['$ref'][2:].split('/'):
        cur=cur[name]
    return cur
def scan(obj):
    if isinstance(obj,dict):
        getref(obj)
        if 'schema' in obj and 'example' in obj:
            s={**obj['schema'],'components':api['components']}
            Draft202012Validator(s).validate(obj['example'])
        for child in obj.values():
            scan(child)
    elif isinstance(obj,list):
        for child in obj:
            scan(child)
scan(api)
for s in api['components']['schemas'].values():
    Draft202012Validator.check_schema(s)
ops=set()
for route,item in api['paths'].items():
    for method,op in item.items():
        if method=='parameters':
            continue
        assert op['operationId'] not in ops
        ops.add(op['operationId'])
        params=[getref(p) for p in item.get('parameters',[])+op.get('parameters',[])]
        assert set(re.findall(r'\{([^}]+)\}',route))=={p['name'] for p in params if p['in']=='path' and p['required']}
        assert op['responses']
        sec=op.get('security',api['security'])
        if route.startswith('/callbacks/'):
            assert not sec and op.get('x-verification')
        else:
            assert sec
            if method!='get':
                assert 'Idempotency-Key' in {p['name'] for p in params}
        for group in sec:
            assert set(group)<=set(api['components']['securitySchemes'])
ws=json.loads((root/'ws.json').read_text())
mcp=json.loads((root/'mcp.json').read_text())
params=mcp['body']['params']
assert mcp['headers']['Mcp-Name']==params['name']
assert mcp['headers']['Mcp-Method']==mcp['body']['method']
assert mcp['headers']['MCP-Protocol-Version']==params['_meta']['io.modelcontextprotocol/protocolVersion']
assert mcp['body']['id']==mcp['response']['id']
assert [e['seq'] for e in ws['success'][1:]]==list(range(4))
assert ws['success'][-1]['retail']['charged_nanos']==str((1000*20+200*60)*1000)
if len(sys.argv)>1:
    old=yaml.safe_load(Path(sys.argv[1]).read_text(encoding='utf8'))
    assert not set(old['paths'])&set(api['paths'])
    for body in [ws['success'][0]['request'],{k:v for k,v in params['arguments'].items() if k!='idempotency_key'}]:
        Draft202012Validator({**old['components']['schemas']['ChatInput'],'components':old['components']}).validate(body)
    print('Phase 1: no path collisions. Chat fixture shapes passed.')
print('Draft checks passed:',len(api['paths']),'paths,',len(ops),'operations.')
