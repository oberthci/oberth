import { expect, test } from 'claude-code/testing'
import type { Run, Snapshot } from '../types'
import { boxRows, duration, notEvidence, table } from './model'

test('all native reasons survive metadata fitting and physical minimum widths', async () => {
  const now = Date.parse('2026-11-18T00:01:00Z')
  for (const reason of ['waiting for a run slot', 'waiting for a node', 'image pull failed', 'held for a fix', 'node memory pressure', 'waiting for quota']) {
    const run: Run = { id: 'cad7d9ec000000000000000000000000', repo: 'origin/team/long-repository', ref: 'refs/heads/long-topic',
      status: 'running', display_reason: reason, created_at: '2026-11-18T00:00:00Z', started_at: '2026-11-18T00:00:00Z', finished_at: null,
      step_count: 2, steps_planned_exact: true, passed: 0, failed: 0, skipped: 0, selected_file: '.oberth/check.yaml' }
    const state: Snapshot = { recent: [run], now, reachable: true, singleProfile: true }
    for (const width of [8, 30, 40, 60, 80, 120]) {
      expect(boxRows(state, 3, width)[1]).toContain(reason)
      expect(table([run], now, width)).toContain(reason)
    }
  }
})

test('terminal duration is frozen through a long decision gap', async () => {
  const now = Date.parse('2026-11-18T00:00:20Z')
  const run = { started_at: '2026-11-17T23:59:59Z', created_at: '2026-11-18T00:00:00Z', finished_at: '2026-11-18T00:00:21Z' } as Run
  expect(duration(run, now)).toBe('22s')
  expect(duration(run, now + 48 * 3600000)).toBe('22s')
})

test('a stale assisted pass keeps its qualification at narrow widths', async () => {
  const now = Date.parse('2026-11-18T00:01:00Z')
  const reason = 'passed before patch; not predictive'
  const run: Run = { id: 'cad7d9ec000000000000000000000000', repo: 'origin/team/long-repository', ref: 'refs/heads/long-topic',
    status: 'passed', display_reason: reason, created_at: '2026-11-18T00:00:00Z', started_at: '2026-11-18T00:00:00Z', finished_at: '2026-11-18T00:00:45Z',
    step_count: 2, steps_planned_exact: true, passed: 2, failed: 0, skipped: 0 }
  expect(notEvidence(run)).toBe(reason)
  const state: Snapshot = { recent: [run], now, reachable: true, singleProfile: true }
  for (const width of [8, 30, 40, 60, 80, 120]) {
    const box = boxRows(state, 3, width)
    const runs = table([run], now, width).split('\n')
    expect(box[1]).toContain('assisted; not checked by every step')
    expect(runs[1]).toContain('assisted; not checked by every step')
    if (width === 60) {
      expect(box).toHaveLength(2)
      expect(runs).toHaveLength(2)
      for (const row of [...box, ...runs]) {
        expect(row).not.toMatch(/[\r\n]/)
        // Every code point in this fixture occupies one terminal cell.
        expect(Array.from(row).length).toBeLessThanOrEqual(width)
      }
      expect(Array.from(boxRows(state, 3, width - 4)[1]!).length + 4).toBeLessThanOrEqual(width)
    }
  }
})
