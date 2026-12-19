import test from 'node:test';
import assert from 'node:assert/strict';
import {parseOTLP, MAX_OTLP_BYTES, MAX_OTLP_SPANS} from '../../internal/dashboard/web/otlp.mjs';

const traceId = 'a'.repeat(32), spanId = 'b'.repeat(16), other = 'c'.repeat(16);
const span = {traceId, spanId, startTimeUnixNano:'1711111111000000001', endTimeUnixNano:'1711111111000000002'};
const file = (...spans) => JSON.stringify({resourceSpans:[{scopeSpans:[{spans}]}]});
const verbose = {includeContent:true};
const attr = (key,value) => ({key:'gen_ai.'+key, value:typeof value === 'string' ? {stringValue:value} : value});
const operation = attr('operation.name','chat');
const part = {type:'text',content:'Assistant answer'};
const assistant = {role:'assistant',parts:[part],finish_reason:'stop'};
const output = (...messages) => attr('output.messages', JSON.stringify(messages));
const withAttrs = (...attributes) => ({...span, attributes});
const read = (...attributes) => parseOTLP(file(withAttrs(...attributes)),verbose).spans[0];

test('metadata keeps only known identifiers, status, usage and explicit relationships', () => {
  const raw = {...span, traceId:traceId.toUpperCase(), name:'private-name', status:{code:2,message:'private-error'},
    parentSpanId:other.toUpperCase(), links:[{traceId:'f'.repeat(32),spanId:other}],
    attributes:[operation, attr('provider.name','openai'), attr('request.model','private-model'),
      attr('usage.input_tokens',{intValue:'105'}), attr('usage.output_tokens',{intValue:0}),
      attr('tool.name','private-tool'),attr('tool.call.arguments','private-arguments'),
      attr('input.messages','private-input'),output(assistant),attr('unknown','private-attr')],
    events:[{name:'private-event'}]};
  const text = file(raw);
  const parsed = parseOTLP(text);
  assert.deepEqual(parsed.warnings,[]);
  assert.deepEqual(parsed.spans,[{
    key:traceId+'/'+spanId,traceId,spanId,parentKey:traceId+'/'+other,links:['f'.repeat(32)+'/'+other],
    provider:'openai',operation:'chat',status:'error',start:span.startTimeUnixNano,end:span.endTimeUnixNano,
    source:'resourceSpans[0].scopeSpans[0].spans[0]', name:'',model:'',tool:'',input:'',output:'',answer:null,
    inputClipped:false,outputClipped:false,inputTokens:105,outputTokens:0,
  }]);
  assert.doesNotMatch(JSON.stringify(parseOTLP(text,{includeContent:'true'})),/private|Assistant answer/);
  const details = parseOTLP(text,verbose).spans[0];
  assert.equal(details.answer,null);
  assert.equal(details.model,'private-model');
  assert.doesNotMatch(JSON.stringify(details),/private-(event|attr|error)/);
  const unknown = parseOTLP(file(withAttrs(attr('operation.name','private-op'), attr('provider.name','private-provider'))));
  assert.doesNotMatch(JSON.stringify(unknown),/private/);
  assert.equal(unknown.spans[0].provider,'unknown');
});

test('preserves explicit cross-trace links, missing parents and source positions in out-of-order exports', () => {
  const child = {...span,parentSpanId:other,links:[{traceId,spanId:other},{traceId,spanId:other}]};
  const doc = {resourceSpans:[{scopeSpans:[{spans:[child]}]},
    {scopeSpans:[{spans:[]},{spans:[{...span,spanId:other},{...span,traceId:'f'.repeat(32)}]}]}]};
  const {spans} = parseOTLP(JSON.stringify(doc));
  assert.equal(spans.length,3);
  assert.equal(spans[0].parentKey,spans[1].key);
  assert.deepEqual(spans[0].links,[spans[1].key]);
  assert.equal(spans[1].source,'resourceSpans[1].scopeSpans[1].spans[0]');
  assert.notEqual(spans[0].key,spans[2].key);
  assert.equal(spans[2].parentKey,null);
  assert.equal(spans[2].invalidParent,undefined);
});

test('invalid IDs cannot become roots or links and malformed records cannot leak into warnings', () => {
  const result = parseOTLP(file(null,{...span,traceId:'0'.repeat(32)},{...span,spanId:'private-id'},
    {...span,parentSpanId:'0'.repeat(16),links:[{spanId:other},{traceId:'private-id',spanId},null]}));
  assert.equal(result.omitted,3);
  assert.equal(result.spans.length,1);
  assert.equal(result.spans[0].invalidParent,true);
  assert.deepEqual(result.spans[0].links,[]);
  assert.match(result.warnings.join(' '),/parent IDs/);
  assert.doesNotMatch(JSON.stringify(result),/private/);
});

test('duplicate exports collapse and conflicting evidence removes every version even with content off', () => {
  const one = withAttrs(operation,output(assistant));
  const copy = {attributes:one.attributes,...span,spanId:spanId.toUpperCase()};
  const {spans,duplicates,omitted} = parseOTLP(file(one,copy));
  assert.deepEqual([spans.length,duplicates,omitted],[1,1,0]);
  const conflict = withAttrs(operation,output({...assistant,parts:[{...part,content:'private conflict'}]}));
  for (const order of [[one,conflict],[conflict,one]]) {
    const result = parseOTLP(file(...order));
    assert.equal(result.omitted,2);
    assert.equal(result.spans.length,0);
    assert.match(result.warnings.join(' '),/Conflicting/);
    assert.doesNotMatch(JSON.stringify(result),/private|Assistant answer/);
  }
});

test('handles protobuf AnyValue maps and arrays and restricts opt-in tool payloads', () => {
  const tool = attr('operation.name','execute_tool');
  const args = attr('tool.call.arguments',{kvlistValue:{values:[{key:'args',value:{arrayValue:{values:[{stringValue:'check'}]}}}]}});
  const result = attr('tool.call.result','{"passed":false}');
  const row = read(tool,args,result,output(assistant));
  assert.equal(row.input,'{"args":["check"]}');
  assert.equal(row.output,'{"passed":false}');
  assert.equal(row.answer,null);
  assert.doesNotMatch(JSON.stringify(parseOTLP(file(withAttrs(tool,args,result)))),/check|passed/);
  assert.equal(read(tool,attr('tool.call.result','{"parts":[{"type":"reasoning","content":"private"}]}')).output,'');
  assert.equal(read(tool,attr('tool.call.arguments',{bytesValue:'private'})).input,'');
});

test('tool JSON strings retain their recorded spelling and size', () => {
  const tool = attr('operation.name','execute_tool');
  for (const payload of ['{"id":9007199254740993,"id":1e400}', '[  1,  2 ]', '['.repeat(1200)+'0'+']'.repeat(1200)]) {
    const row = read(tool,attr('tool.call.arguments',payload),attr('tool.call.result',payload));
    assert.equal(row.input,payload);
    assert.equal(row.output,payload);
  }
});

test('opt-in model content accepts both structured and stringified messages, filtering private parts', () => {
  const input = attr('input.messages', {arrayValue:{values:[{kvlistValue:{values:[
    {key:'role',value:{stringValue:'user'}},
    {key:'parts',value:{arrayValue:{values:[{kvlistValue:{values:[
      {key:'type',value:{stringValue:'text'}},{key:'content',value:{stringValue:'Question'}}
    ]}}]}}}
  ]}}]}});
  const row = read(operation,input,output(assistant),attr('system','anthropic'),attr('system_instructions','private'));
  assert.equal(row.input,'Question');
  assert.equal(row.prompt,'Question');
  assert.equal(row.output,part.content);
  assert.equal(row.answer,part.content);
  assert.equal(row.provider,'anthropic');
  assert.doesNotMatch(JSON.stringify(row),/private/);
  const mixed = read(operation,output({...assistant,parts:[{type:'reasoning',content:'private'},part]}));
  assert.equal(mixed.output,part.content);
  assert.equal(mixed.answer,null);
  assert.doesNotMatch(JSON.stringify(mixed),/private/);
});

test('a prompt needs a complete user message on a model call with explicit content consent', () => {
  const question = {role:'user',parts:[{type:'text',content:' private question '}]};
  const input = (...messages) => attr('input.messages', JSON.stringify(messages));
  const valid = input(question), raw = withAttrs(operation, valid);
  assert.equal(read(operation, valid).prompt, ' private question ');
  assert.doesNotMatch(JSON.stringify(parseOTLP(file(raw))), /private question|prompt/);
  for (const candidate of [
    input(question,question),input(assistant),input({...question,extra:true}),
    input({...question,parts:[part,part]}),input({...question,parts:[{...part,extra:true}]}),
    input({...question,parts:[{type:'image'},part]}),input({...question,parts:[{...part,content:' '}]}),
    input({...question,parts:[{...part,content:'x'.repeat(8193)}]}),
  ]) assert.equal(read(operation,candidate).prompt, undefined);
  assert.equal(read(attr('operation.name','invoke_agent'),valid).prompt, undefined);
  assert.equal(read(operation,valid,valid).prompt, undefined);
  for (const changes of [{droppedAttributesCount:1},{status:{code:2}},{status:{code:99}}]) {
    assert.equal(parseOTLP(file({...raw,...changes}),verbose).spans[0].prompt, undefined);
  }
});

test('only one unambiguous, complete model answer qualifies for a literal check', () => {
  for (const candidate of [
    output(assistant,assistant),output({...assistant,finish_reason:'length'}),output({...assistant,finish_reason:undefined}),
    output({...assistant,parts:[part,part]}),output({...assistant,role:'user'}),output({...assistant,role:'system'}),
    output({...assistant,parts:[{...part,extra:true}]}),output({...assistant,parts:[{...part,content:' '.repeat(5)}]}),
    output({...assistant,parts:[{...part,content:'x'.repeat(8193)}]}),
    attr('output.messages','not valid JSON'),
  ]) assert.equal(read(operation,candidate).answer,null);
  assert.equal(read(attr('operation.name','invoke_agent'),output(assistant)).answer,null);
  assert.equal(read(operation,output(assistant),output(assistant)).answer,null);
  assert.equal(parseOTLP(file({...withAttrs(operation,output(assistant)),droppedAttributesCount:1}),verbose).spans[0].answer,null);
});

test('separate answers keep visible boundaries and cannot be scored as a single result', () => {
  const result = read(operation,output(assistant,{...assistant,parts:[{...part,content:'Alternative'}]}));
  assert.equal(result.output,'[1 · assistant]\nAssistant answer\n[2 · assistant]\nAlternative');
  assert.equal(result.answer,null);
});

test('unsafe timings, malformed counts and missing status stay unavailable', () => {
  const result = parseOTLP(file({...withAttrs(attr('usage.input_tokens',{intValue:'9007199254740993'}),
    attr('usage.output_tokens',{intValue:-1})), startTimeUnixNano:'0', endTimeUnixNano:'18446744073709551616'}));
  const row = result.spans[0];
  assert.deepEqual([row.start,row.end,row.inputTokens,row.outputTokens,row.status],[null,null,null,null,'unset']);
  assert.ok(result.warnings.length);
  const exact = parseOTLP(file(span).replace('"'+span.startTimeUnixNano+'"',span.startTimeUnixNano));
  assert.ok([null,span.startTimeUnixNano].includes(exact.spans[0].start));
});

test('bounds projection, checks for conflicts beyond the limit and uses safe parse errors', () => {
  const many = Array.from({length:MAX_OTLP_SPANS+1},(_,i) => ({...span,spanId:(i+1).toString(16).padStart(16,'0')}));
  const result = parseOTLP(file(...many,{...many[0],name:'conflict'}));
  assert.equal(result.spans.length,MAX_OTLP_SPANS-1);
  assert.equal(result.omitted,3);
  assert.match(result.warnings.join(' '),/500/);
  assert.throws(() => parseOTLP('é'.repeat(MAX_OTLP_BYTES/2+1)),/8 MiB/);
  assert.throws(() => parseOTLP('private-json'),err => !err.message.includes('private'));
  assert.throws(() => parseOTLP('{"other":"private"}'),/resourceSpans/);
  const result2 = parseOTLP(file(withAttrs(attr('operation.name','execute_tool'),attr('tool.call.result','x'.repeat(9000)))),verbose);
  assert.equal(result2.spans[0].output.length,8192);
  assert.equal(result2.spans[0].outputClipped,true);
  assert.equal(result2.spans[0].inputClipped,false);
  assert.match(result2.warnings.join(' '),/shortened/);
});
