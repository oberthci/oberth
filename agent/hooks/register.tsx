import { atom, read, update } from 'claude-code'
import type { EngineInterface, On, PluginOptions, Register, Timer } from 'claude-code'
import type { ObservedRun as Run, Snapshot } from '../types'
import { checkedExecutable, list, profiles, SETUP } from './client'
import { boxRows, limit, notEvidence, profileProblems, PROFILE_REASON, REFRESH_MS, shown, SHOWN_REASON, SHOWN_REMEDY, table, visible } from './model'

const empty: Snapshot = { recent: [], reachable: false, now: 0, singleProfile: false }
const snapshot = atom({ plugin: 'oberth', key: 'snapshot' } as const, empty, { shape: 'runs-2' })
// The box's round border and one cell of padding on each side.
const FRAME = 4
const errorText = (error: unknown) => error instanceof Error ? error.message : 'Unable to read Oberth runs.'
// Each refresh is one list read per profile. Pending automatic and explicit reads share a round.
type Page = Awaited<ReturnType<typeof list>>
type Loop = { count: number; timer?: Timer; pending?: Promise<Page>; pendingCount?: number; stopped?: boolean }

function poll($: EngineInterface, options: PluginOptions, loop: Loop, count = loop.count): Promise<Page> {
  if (loop.stopped) return Promise.reject(new Error('Session ended.'))
  if (loop.pending) {
    const requested = loop.pendingCount ?? 0
    return loop.pending.then(page => count <= requested ? page : poll($, options, loop, count))
  }
  loop.pendingCount = count
  loop.pending = refresh($, options, loop, count).finally(() => { loop.pending = undefined })
  return loop.pending
}

async function refresh($: EngineInterface, options: PluginOptions, loop: Loop, count: number): Promise<Page> {
  try {
    const page = await list($, options, count)
    const now = await $.clock.now()
    if (!loop.stopped) await update($, snapshot, () => ({
      recent: page.runs, reachable: true, now, clocks: page.clocks,
      unavailable: page.errors.map(error => error.profile),
      singleProfile: page.clocks.length + page.errors.length === 1,
    }))
    return page
  } catch (error) {
    if (!loop.stopped) await update($, snapshot, state => ({ ...state, recent: [], reachable: false }))
    throw error
  }
}

function commands(on: On, options: PluginOptions, current: () => Loop) {
  on('command.run', { command: 'oberth-runs' }, async ($, e) => {
    try {
      const arg = e.args.trim()
      const match = /^(?:--limit[= ](\d+))?$/.exec(arg)
      if (!match) throw new Error('Use /oberth-runs [--limit=N].')
      const count = limit(match[1])
      const page = await poll($, options, current(), count)
      const single = page.clocks.length + page.errors.length === 1
      const problems = page.errors.map(error => single ? error.reason : `Profile ${JSON.stringify(error.profile)}: ${error.reason}`)
      const rows = page.runs.length || !problems.length ? table(page.runs.slice(0, count), await $.clock.now(), e.presentation.columns) : ''
      return { text: [rows, ...problems].filter(Boolean).join('\n') }
    } catch (error) { return { text: errorText(error) } }
  })

}

// The person's commands only: model tools here would be MCP server "oberth", the joined
// bridge's name, and the bridge already serves the model.
async function registerCommands($: EngineInterface) {
  await $.command.register({ name: 'oberth-runs', description: 'Show recent Oberth runs (/oberth-runs [--limit=N]).' })
}

// The setup notice the box needs before it can read runs, or none.
async function missingSetup($: EngineInterface, options: PluginOptions): Promise<{ key: string; text: string; mark?: string } | undefined> {
  try { await checkedExecutable($, options) } catch { return { key: 'executable-notice', text: SETUP } }
  try { await profiles($, options) } catch (error) { return { key: 'profile-notice', text: errorText(error), mark: String(options.profile) } }
  return undefined
}

async function setupNotice($: EngineInterface, key: string, message: string, mark: unknown = true) {
  if (await $.store.get(key) === mark) return
  await $.store.set(key, mark)
  await $.ui.toast(message)
}

export const register: Register = (on, options) => {
  const count = shown(options.runs)
  let loop: Loop = { count: count ?? 0 }
  on('session.start', async ($, e, next) => {
    loop.stopped = true
    loop.timer?.cancel()
    const current: Loop = { count: count ?? 0 }
    loop = current
    await registerCommands($)
    if (count === undefined) await setupNotice($, 'runs-notice', `${SHOWN_REASON} ${SHOWN_REMEDY}`, String(options.runs))
    const missing = await missingSetup($, options)
    if (current.stopped) return next(e)
    if (missing) {
      await update($, snapshot, () => empty)
      await setupNotice($, missing.key, missing.text, missing.mark)
    } else {
      if (current.count) void poll($, options, current).catch(() => {})
      if (current.count) current.timer = $.clock.every(REFRESH_MS, () => {
        if (!current.stopped && !current.pending) void poll($, options, current).catch(() => {})
      })
    }
    return next(e)
  })
  on('session.end', async ($, e, next) => {
    loop.stopped = true
    loop.timer?.cancel()
    await update($, snapshot, () => empty)
    return next(e)
  })
  commands(on, options, () => loop)
  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    if (e.props.hasSurvey) return next(e)
    const state = await read($, snapshot)
    const rows = visible(state, loop.count)
    const columns = e.props.bodyColumns
    const width = Number.isFinite(columns) ? Math.max(0, Math.floor(columns)) : 84
    const unavailable = loop.count ? state.unavailable ?? [] : []
    const compact = state.singleProfile && unavailable.length > 0
    const problems = compact ? (PROFILE_REASON.length <= width - (rows.length ? FRAME : 0) ? [PROFILE_REASON] : []) : profileProblems(unavailable)
    if (!rows.length && !problems.length) return next(e)
    const problemWidth = width > FRAME ? width : 84
    const [header, ...lines] = boxRows(state, loop.count, e.props.bodyColumns - FRAME)
    const { Box, Text } = $.ui.resolve(e)
    if (compact && !rows.length) return <Text wrap="truncate-end" color="yellow">{PROFILE_REASON}</Text>
    // A pass that is not evidence is grey, as other runs that are no result, never green.
    const color = (run: Run) => run.status === 'passed' ? (notEvidence(run) ? 'gray' : 'green') : run.status === 'failed' ? 'red' : run.status === 'cancelled' ? 'gray' : 'yellow'
    return <Box flexDirection="column" alignSelf="flex-start" borderStyle="round" borderColor="gray" paddingX={1} width={problems.length && !compact ? problemWidth : undefined}>
      {rows.length > 0 && <Text wrap="wrap" dimColor>{header}</Text>}
      {rows.map((run, index) => <Text wrap="wrap" color={color(run)}>{lines[index]}</Text>)}
      {problems.map(problem => <Text wrap={compact ? 'truncate-end' : 'wrap'} color="yellow">{problem}</Text>)}
    </Box>
  })
}
