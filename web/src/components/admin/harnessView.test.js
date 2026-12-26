import test from 'node:test'
import assert from 'node:assert/strict'
import { duration, timeline, usage } from './harnessView.js'
import { performanceReport } from './harnessPerformance.js'

test('实测起点包含 0、空隙和并行重叠，坐标上限取最晚结束时间', () => {
  const events = [{startMs:0, ms:10}, {startMs:5000, ms:8000}, {startMs:5003, ms:10}]
  const trace = timeline(events)
  assert.equal(trace.measured, true)
  assert.deepEqual(trace.rows.map(e => e.start), [0, 5000, 5003])
  assert.ok(trace.step * 5 >= 13000)
  delete events[0].startMs
  assert.equal(timeline(events).measured, false)
  assert.deepEqual(timeline(events).rows.map(e => e.start), [0, 10, 8010])
})

test('技能分析只计算成功且有合法起止时间的样本，不改变原始顺序', () => {
  const runs = Array.from({length:20}, (_, i) => ({
    id:i, skill:'review', status:'completed', createdAt:new Date(0).toISOString(),
    finishedAt:new Date(20-i).toISOString(), events:[
      {kind:'model',name:'a',ms:5,status:'ok'}, {kind:'tool',name:'a',ms:i,status:'failed'},
    ],
  }))
  const report = performanceReport([...runs, {skill:'review',status:'failed'},
    {...runs[0],status:'running'}, {...runs[0],status:'canceled'}, {...runs[0],finishedAt:'??'},
    {...runs[0],skill:'other'}, {...runs[0],finishedAt:new Date(-1).toISOString()}], 'review')
  assert.deepEqual([report.size,report.failed,report.p50,report.p95], [20,1,10,19])
  assert.deepEqual(report.slow.map(s=>s.id), [0,1,2,3,4])
  assert.equal(report.slow[0].longest.kind, 'model')
  assert.deepEqual(report.calls.map(g=>[g.kind,g.failed,g.p95]), [['tool',20,18],['model',0,5]])
  assert.equal(runs[0].id, 0)
})

test('没有样本、没有事件与真实零毫秒分别展示', () => {
  assert.equal(performanceReport([]).p95,null)
  const timestamp = '2026-01-01T00:00:00Z'
  const report = performanceReport([{createdAt:timestamp,finishedAt:timestamp,status:'completed'}])
  assert.equal(report.p95,0)
  assert.equal(report.slow[0].longest,null)
  assert.deepEqual(report.calls,[])
})

test('控制台按事件累计位置，区分工具、模型与服务端总用时', () => {
  const events = [
    {kind:'model',ms:950,promptTokens:210,completionTokens:31},
    {kind:'tool',ms:10},
    {kind:'model',ms:650,promptTokens:380,completionTokens:50},
  ]
  const trace = timeline(events)
  assert.deepEqual(trace.rows.map(e => e.start),[0,950,960])
  assert.equal(trace.models, 2)
  assert.equal(trace.output, 81)
  assert.equal(trace.input + trace.output, usage(events))
  assert.equal(duration({ createdAt:'2026-01-01T00:00:00Z', finishedAt:'2026-01-01T00:00:02.542Z' }),'2.54')
  assert.ok(trace.step * 5 >= 1610)
})

test('进行中、无记录和零耗时任务不会显示虚构时长或产生无效坐标', () => {
  assert.equal(duration({createdAt:'2026-01-01T00:00:00Z'}),null)
  assert.equal(usage(null),0)
  assert.ok(timeline([]).step > 0)
  assert.ok(timeline([{kind:'tool',ms:0}]).step > 0)
})
