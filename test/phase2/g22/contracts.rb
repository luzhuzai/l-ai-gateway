# Offline vectors for the schema keywords used here. This is not a general OAS linter.
require 'yaml'
require 'json'
require 'time'

def expect(value)
  raise "contract mismatch at line #{caller_locations(1, 1)[0].lineno}" unless value
end

def resolve(root, ref)
  expect(ref.start_with?('#/'))
  ref.split('/').drop(1).reduce(root) { |v,k| v.fetch(k) }
end

def valid(root, schema, value)
  if schema.key?('$ref')
    return valid(root, resolve(root, schema.fetch('$ref')), value)
  end
  if schema.key?('oneOf')
    return false unless schema['oneOf'].count { |s| valid(root, s, value) } == 1
  end
  return false if schema.key?('not') && valid(root,schema['not'],value)
  return false unless schema.fetch('allOf', []).all? { |s| valid(root, s, value) }
  return false if schema.key?('const') && schema['const'] != value
  return false if schema.key?('enum') && !schema['enum'].include?(value)
  types = {'integer'=>Integer,'string'=>String,'object'=>Hash,'array'=>Array,'null'=>NilClass}
  if schema['type'] == 'boolean'
    return [true,false].include?(value)
  end
  return false if schema['type'] && !value.is_a?(types.fetch(schema['type']))
  case value
  when Hash
    props = schema.fetch('properties', {})
    return false if schema['additionalProperties'] == false && !(value.keys - props.keys).empty?
    return false unless (schema.fetch('required', []) - value.keys).empty?
    value.all? { |k,v| !props.key?(k) || valid(root, props[k], v) }
  when Array
    return false if schema['uniqueItems'] && value.uniq != value
    value.size.between?(schema.fetch('minItems',0),schema.fetch('maxItems',value.size)) &&
      value.all? { |v| valid(root, schema.fetch('items',{}), v) }
  when String
    return false if schema['pattern'] && !Regexp.new(schema['pattern']).match?(value)
    return false if schema['format']=='uuid' && !/\A[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}\z/.match?(value)
    Time.iso8601(value) if schema['format']=='date-time'
    value.size.between?(schema.fetch('minLength',0),schema.fetch('maxLength',value.size))
  when Integer
    value >= schema.fetch('minimum',value)
  else
    true
  end
rescue ArgumentError
  false
end

def check_refs(root, node)
  if node.is_a?(Hash)
    resolve(root,node['$ref']) if node['$ref']
    node.each_value { |v| check_refs(root,v) }
  elsif node.is_a?(Array)
    node.each { |v| check_refs(root,v) }
  end
end

base = File.expand_path('../../..', __dir__)
old, api = ['openapi.yaml','phase2/openapi.yaml'].map { |file| YAML.safe_load(File.read("#{base}/contracts/#{file}")) }
check_refs(api,api)
expect(api.dig('info','version') == '2.0.0')
expect(old['paths'].length == 5 && (old['paths'].keys & api['paths'].keys).empty?)
expect(old.dig('components','parameters','IdempotencyKey','schema') == api.dig('components','parameters','IdempotencyKey','schema'))
ids = []
console = []
api.fetch('paths').each do |path, item|
  item.each do |method, op|
    next if method=='parameters'
    ids << op.fetch('operationId')
    params = (item.fetch('parameters',[]) + op.fetch('parameters',[])).map { |p| p['$ref'] ? resolve(api,p['$ref']) : p }
    expect(params.select { |p| p['in']=='path' && p['required'] }.map { |p| p['name'] }.sort == path.scan(/\{(\w+)\}/).flatten.sort)
    headers = params.map { |p| p['name'] }
    auth = op.fetch('security',api['security'])
    if path.start_with?('/public','/callbacks')
      expect(auth.empty?)
      next
    end
    scheme = path.start_with?('/console') ? 'ConsoleSession' : (path.start_with?('/ops') ? 'OpsSession' : 'GatewayKey')
    if scheme == 'ConsoleSession'
      context = params.select { |p| p['name'] == 'X-Context-Version' }
      expect(context.empty? || (context.size == 1 && context.first['in'] == 'header' &&
        context.first['required'] == true && context.first['schema'] == {'type'=>'integer','minimum'=>1}))
      console << {method: method.upcase, path: path, permission: op.fetch('x-permission'), context: !context.empty?}
    end
    required = [scheme]
    if method!='get'
      expect(headers.include?('Idempotency-Key'))
      if scheme!='GatewayKey'
        expect(headers.include?('Origin'))
        required << 'Csrf'
        expect(op.fetch('x-audit').include?('actor'))
      end
    end
    expect(auth.size==1 && auth.first.keys.sort == required.sort && !op.fetch('x-permission').empty?)
  end
end
expect(ids.uniq.size==ids.size && ids.size==27)
schemas = api.dig('components','schemas')
order = api.dig('paths','/console/v1/orders','post')
checkout = api.dig('paths','/console/v1/orders/{order_id}/payment-attempts','post')
expect(order['x-merchant-binding']=='order-creation' && checkout['x-merchant-binding']=='frozen-channel')
[[order,{'sku'=>'demo','offer_version'=>'v1'}],[checkout,{'channel'=>'card'}]].each do |operation,fields|
  body = operation.dig('requestBody','content','application/json','schema')
  expect(valid(api,body,fields))
  %w[merchant_ref environment app_ref amount_minor currency tenant_id].each do |extra|
    expect(!valid(api,body,fields.merge(extra=>'untrusted')))
  end
end
showcase = api.dig('paths','/public/v1/showcase/{slug}','get','responses','200','content','application/json','schema')
expect(resolve(api,showcase.fetch('$ref')) == schemas.fetch('Showcase'))
expect(schemas['Showcase']['properties'].keys.sort==%w[docs_slug logo_asset model_aliases slug summary title])
show = {'slug'=>'demo','title'=>'demo','summary'=>'text','logo_asset'=>'logo','docs_slug'=>'demo','model_aliases'=>['chat']}
expect(valid(api,schemas['Showcase'],show))
{'title'=>['界',80],'summary'=>['文',500],'slug'=>['a',64],'docs_slug'=>['a',64],'logo_asset'=>['A',64]}.each do |field,(unit,limit)|
  expect(valid(api,showcase,show.merge(field=>unit*limit)))
  ['',unit*(limit+1)].each { |value| expect(!valid(api,showcase,show.merge(field=>value))) }
end
models = ['A'*64,'a'*64] + (2...100).map { |i| "model_#{i}" }
[[],models].each { |aliases| expect(valid(api,showcase,show.merge('model_aliases'=>aliases))) }
[models+['last'],%w[chat other chat],['a'*65],[''],['chat,other']].each do |aliases|
  expect(!valid(api,showcase,show.merge('model_aliases'=>aliases)))
end
%w[tenant_id project_id principal_id secret usage].each { |k| expect(!valid(api,schemas['Showcase'],show.merge(k=>'bad'))) }
expect(!valid(api,schemas['Showcase'],show.merge('logo_asset'=>'https://invalid.example')))
expect(valid(api,schemas['Nanos'],'50000000'))
[50,'01','-1','1.2'].each { |v| expect(!valid(api,schemas['Nanos'],v)) }

ws,mcp,events = %w[ws mcp events].map do |name|
  schema = JSON.parse(File.read("#{base}/contracts/phase2/#{name}.schema.json"))
  check_refs(schema,schema)
  schema
end
frames,client = %w[ws mcp].map { |name| JSON.parse(File.read("#{base}/docs/phase2/contracts/#{name}.json")) }
([frames['browser_auth']] + frames['success'] + frames['cancel_after_first_delta_alternative']).each { |frame| expect(valid(ws,ws,frame)) }
expect(!valid(ws,ws,frames['success'][1].merge('seq'=>1)))
expect(!valid(ws,ws,frames['success'][0].reject { |k,_| k=='idempotency_key' }))
expect(!valid(ws,ws,frames['success'].last.merge('retail'=>{'currency'=>'CNY','status'=>'PENDING','charged_nanos'=>'0'})))
expect(valid(mcp,mcp,client['body']) && valid(mcp,mcp,client['response']))
args = client['body']['params']['arguments']
args['route']='forbidden'
expect(!valid(mcp,mcp,client['body']))
args.delete('route')
client['body']['params']['_meta']['io.modelcontextprotocol/protocolVersion']='unknown'
expect(!valid(mcp,mcp,client['body']))
id = frames['success'][1]['request_id']
list = api.dig('paths','/console/v1/tenants/{tenant_id}/projects','get')
cursor = list.fetch('parameters').find { |p| p['in']=='query' && p['name']=='cursor' }
expect(cursor && !cursor['required'])
page = list.dig('responses','200','content','application/json','schema')
expect(resolve(api,page.fetch('$ref')) == schemas.fetch('ProjectList'))
expect(cursor['schema'] == schemas.dig('ProjectList','properties','next_cursor'))
projects = Array.new(100) { {'project_id'=>id,'name'=>'test','environment'=>'sandbox'} }
last = {'has_more'=>false,'items'=>projects}
more = last.merge('has_more'=>true,'next_cursor'=>'a'*90)
expect(valid(api,page,last) && valid(api,page,last.merge('items'=>[])) && valid(api,page,more))
[last.merge('has_more'=>true),last.merge('next_cursor'=>'a'*90),last.merge('items'=>projects*2),
 more.merge('items'=>[]),more.merge('next_cursor'=>''),more.merge('next_cursor'=>'a'*513)].each do |bad|
  expect(!valid(api,page,bad))
end
mapping = events.fetch('allOf').last.fetch('oneOf').map do |s|
  %w[event_type aggregate_type].map { |k| s.fetch('properties').fetch(k).fetch('const') }
end
expect(mapping.sort == %w[identity.registered/user callback.received/inbox membership.changed/membership
  showcase.changed/project credential.revoked/credential price.published/contract request.registered/request
  usage.recorded/attempt retail.changed/hold order.changed/order].map { |m| m.split('/') }.sort)
scope = %w[tenant_id project_id principal_id request_id attempt_id].map { |k| [k,id] }.to_h
event = {'event_type'=>'usage.recorded','aggregate_type'=>'attempt','event_id'=>id,'aggregate_id'=>id,
  'trace_id'=>id,'revision'=>1,'schema_version'=>1,'scope'=>scope,'occurred_at'=>'2026-01-01T00:00:00Z',
  'payload'=>{'meter'=>'text','source'=>'loopback','units'=>3}}
expect(valid(events,events,event))
expect(!valid(events,events,event.merge('aggregate_type'=>'request')))
expect(!valid(events,events,event.merge('schema_version'=>2)))
expect(!valid(events,events,event.merge('payload'=>event['payload'].merge('body'=>'bad'))))
scope.keys.each { |name| expect(!valid(events,events,event.merge('scope'=>scope.reject { |k,_| k==name }))) }
puts JSON.generate(console)
