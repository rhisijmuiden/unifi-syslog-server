// SPDX-License-Identifier: AGPL-3.0-or-later

// Live attack map: blocked inbound traffic drawn as arrows from the source
// country to the firewall. Runs on the live tail (/api/live) and can show
// generated demo traffic. Meant to run fullscreen on a wall display.

import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { geoArea, geoCentroid, geoGraticule10, geoNaturalEarth1, geoPath } from 'd3-geo'
import { feature } from 'topojson-client'
import type { Feature, FeatureCollection, Geometry, MultiPolygon, Polygon } from 'geojson'
import type { Topology } from 'topojson-specification'
import { Check, Copy, Link2, Maximize2, Minimize2, Minus, Pause, Play, Plus, Radar, Radio, RotateCcw, Settings2, ShieldCheck, Sparkles, Trash2 } from 'lucide-react'
import { api, can, type LogRow } from '../api'
import { useAuth } from '../App'
import { t } from '../i18n'
import { countryName, flag, numericToAlpha2 } from '../lib/countries'
import { fmtNum } from '../lib/format'
import { Button, cx, Field, Input, Modal, Select, Spinner, useToast } from '../components/ui'

// ---------------------------------------------------------------- geometry

type Country = Feature<Geometry, { name: string }> & { id?: string }
const W = 960, H = 500

let cache: Promise<Country[]> | null = null
function loadCountries() {
  cache ??= import('world-atlas/countries-110m.json').then((m) => {
    const topo = m.default as unknown as Topology
    const all = (feature(topo, topo.objects.countries) as unknown as FeatureCollection<Geometry, { name: string }>).features as Country[]
    return all.filter((c) => c.id !== '010') // Antarctica only wastes space here
  })
  return cache
}

const alpha2 = (c: Country) => (c.id ? numericToAlpha2[c.id] : c.properties.name === 'Kosovo' ? 'XK' : '') ?? ''

// Centroid of the largest polygon, so France is not placed in the Atlantic
// because of French Guiana and the US not in Canada because of Alaska.
function mainCentroid(c: Country): [number, number] {
  const g = c.geometry
  if (g.type === 'MultiPolygon') {
    let best: Polygon | null = null, area = -1
    for (const coords of (g as MultiPolygon).coordinates) {
      const p: Polygon = { type: 'Polygon', coordinates: coords }
      const a = geoArea(p)
      if (a > area) { area = a; best = p }
    }
    if (best) return geoCentroid(best) as [number, number]
  }
  return geoCentroid(c) as [number, number]
}

// Small fixed offset per IP so arrows from one country do not all overlap.
function jitter(ip: string): [number, number] {
  let h = 2166136261
  for (let i = 0; i < ip.length; i++) h = Math.imul(h ^ ip.charCodeAt(i), 16777619)
  return [((h & 0xff) / 255 - 0.5) * 5, (((h >>> 8) & 0xff) / 255 - 0.5) * 3]
}

// ------------------------------------------------------------------ events

type Kind = 'firewall' | 'ips'
interface Attack {
  id: string
  ts: number
  cc: string
  ip: string
  port: number
  proto: string
  kind: Kind
  rule: string
  site: string
}

/** A firewall (shield) on the map; site "" takes every site without its own. */
export interface Firewall { site: string; label: string; country: string; lat: number; lon: number }

// Without settings the shield goes to the country of the browser locale.
function defaultFirewall(): Firewall {
  let cc = 'NL'
  try { cc = new Intl.Locale(navigator.language).maximize().region ?? cc } catch { /* keep NL */ }
  return { site: '', label: '', country: cc, lat: 0, lon: 0 }
}

const KIND_COLOR: Record<Kind, string> = { firewall: '#fb7185', ips: '#c084fc' }
const SHIELD = '#22d3ee'

const SERVICES: Record<number, string> = {
  21: 'FTP', 22: 'SSH', 23: 'Telnet', 25: 'SMTP', 53: 'DNS', 80: 'HTTP', 110: 'POP3', 123: 'NTP', 135: 'MS-RPC', 161: 'SNMP',
  443: 'HTTPS', 445: 'SMB', 1433: 'MSSQL', 1723: 'PPTP', 1900: 'SSDP', 2375: 'Docker', 3306: 'MySQL', 3389: 'RDP', 5060: 'SIP',
  5432: 'PostgreSQL', 5900: 'VNC', 6379: 'Redis', 8080: 'HTTP-alt', 8443: 'HTTPS-alt', 9200: 'Elastic', 11211: 'Memcached', 27017: 'MongoDB',
}
const service = (port: number) => (port ? SERVICES[port] ?? String(port) : '—')

function fromRow(r: LogRow): Attack | null {
  const cc = (r.fields?.src_country ?? '').toUpperCase()
  if (!cc || !r.src_ip) return null
  return {
    id: `${r.ts}-${r.src_ip}-${r.dst_port}-${Math.random()}`,
    ts: Date.parse(r.ts) || Date.now(),
    cc, ip: r.src_ip, port: r.dst_port, proto: (r.proto || '').toUpperCase(),
    kind: r.category === 'ips' ? 'ips' : 'firewall',
    rule: r.rule,
    site: r.site,
  }
}

// Demo traffic: weighted countries and the ports scanners usually try.
const DEMO_SOURCES: [string, number, string[]][] = [
  ['CN', 18, ['218.92', '61.177', '222.186']], ['US', 12, ['45.33', '104.248', '167.94']], ['RU', 12, ['185.220', '91.240', '45.141']],
  ['BR', 6, ['177.54', '189.112']], ['IN', 6, ['103.145', '117.211']], ['DE', 5, ['193.142', '5.188']], ['VN', 4, ['14.161', '113.160']],
  ['NL', 4, ['89.248', '80.82']], ['KR', 3, ['121.143']], ['IR', 3, ['5.160']], ['UA', 3, ['91.196']], ['ID', 3, ['36.92']],
  ['GB', 3, ['141.98']], ['FR', 3, ['51.159']], ['SG', 3, ['159.89']], ['TW', 2, ['114.35']], ['TR', 2, ['88.248']], ['MX', 2, ['187.190']],
  ['CA', 2, ['142.93']], ['JP', 2, ['133.242']], ['TH', 2, ['171.97']], ['AR', 1, ['181.47']], ['ZA', 1, ['41.216']], ['NG', 1, ['105.112']],
  ['EG', 1, ['156.204']], ['AU', 1, ['103.75']], ['PK', 1, ['39.45']], ['RO', 2, ['89.38']], ['BG', 1, ['94.156']],
]
const DEMO_PORTS: [number, number][] = [[22, 20], [23, 10], [3389, 10], [445, 7], [80, 6], [443, 5], [8080, 5], [5060, 4], [1433, 4], [3306, 3],
  [6379, 3], [5900, 3], [2375, 2], [25, 2], [9200, 2], [27017, 2], [8443, 2], [161, 1], [123, 1], [11211, 1]]
const DEMO_SIGS = ['ET SCAN Suspicious inbound to MSSQL port 1433', 'ET EXPLOIT Apache log4j RCE Attempt (CVE-2021-44228)', 'ET SCAN NMAP -sS window 1024',
  'ET DROP Spamhaus DROP Listed Traffic Inbound', 'ET SCAN Potential SSH Scan', 'ET POLICY RDP connection request', 'ET CINS Active Threat Intelligence Poor Reputation IP']
const DEMO_RULES = ['WAN_LOCAL-default-D', 'WAN_IN-default-D', 'Block geo region', 'Block threat list']

function pick<T>(list: [T, number][]): T {
  const total = list.reduce((s, [, w]) => s + w, 0)
  let r = Math.random() * total
  for (const [v, w] of list) if ((r -= w) <= 0) return v
  return list[0][0]
}
let demoSeq = 0
function demoAttack(sites: string[], src?: { cc: string; ip: string; site: string }): Attack {
  const s = DEMO_SOURCES.map(([cc, w, p]) => [[cc, p], w] as [[string, string[]], number])
  const [cc, prefixes] = src ? [src.cc, []] : pick(s)
  const ip = src?.ip ?? `${prefixes[Math.floor(Math.random() * prefixes.length)]}.${Math.floor(Math.random() * 255)}.${1 + Math.floor(Math.random() * 253)}`
  const ips = Math.random() < 0.15
  return {
    id: `demo-${++demoSeq}`, ts: Date.now(), cc, ip,
    port: src ? 1 + Math.floor(Math.random() * 10000) : pick(DEMO_PORTS),
    proto: Math.random() < 0.88 ? 'TCP' : 'UDP',
    kind: ips ? 'ips' : 'firewall',
    site: src?.site ?? sites[Math.floor(Math.random() * sites.length)] ?? '',
    rule: ips ? DEMO_SIGS[Math.floor(Math.random() * DEMO_SIGS.length)] : DEMO_RULES[Math.floor(Math.random() * DEMO_RULES.length)],
  }
}

// ---------------------------------------------------------------- page

type Mode = 'live' | 'demo'
const WINDOW_MS = 15 * 60_000
const LIVE_QUERY = 'category:firewall action:block OR category:ips'

// 24-hour time, also in English, as on a SOC wall clock.
// hour12 as well: engines before Chrome 73 (old signage players) ignore hourCycle.
const time24 = (d: Date | number) => new Date(d).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23', hour12: false })

// Fullscreen API with the webkit-prefixed fallback of old engines (Chrome < 71,
// Samsung Tizen signage players), where requestFullscreen may not return a promise.
type FsDoc = Document & { webkitFullscreenElement?: Element | null; webkitExitFullscreen?: () => void }
type FsEl = HTMLElement & { webkitRequestFullscreen?: () => void }
const fsElement = () => document.fullscreenElement ?? (document as FsDoc).webkitFullscreenElement ?? null
function fsExit() {
  const d = document as FsDoc
  if (d.exitFullscreen) void d.exitFullscreen()?.catch?.(() => {})
  else d.webkitExitFullscreen?.()
}
function fsRequest(el: FsEl, onFail: () => void) {
  try {
    const p = el.requestFullscreen ? el.requestFullscreen() : el.webkitRequestFullscreen?.()
    if (p && typeof p.catch === 'function') p.catch(onFail)
    else if (!el.requestFullscreen && !el.webkitRequestFullscreen) onFail()
  } catch { onFail() }
}

interface PublicRow { ts: string; cc: string; ip: string; port: number; proto: string; kind: Kind; rule?: string; site: string }

/** The live attack map. With share set, it is the public page of that link: no session, live data only. */
export default function AttackMap({ share }: { share?: string } = {}) {
  const rootRef = useRef<HTMLDivElement>(null)
  const [countries, setCountries] = useState<Country[] | null>(null)
  useEffect(() => { loadCountries().then(setCountries) }, [])

  const [mode, setMode] = useState<Mode>(() => (!share && new URLSearchParams(window.location.search).get('demo') ? 'demo' : 'live'))
  const [paused, setPaused] = useState(false)
  const [full, setFull] = useState(false)
  const [error, setError] = useState<string>()
  const [lastLive, setLastLive] = useState(Date.now())
  const [clock, setClock] = useState(new Date())
  const auth = useAuth() as ReturnType<typeof useAuth> | null // null on a public link
  const isAdmin = !share && !!auth && can.admin(auth.user)
  const [firewalls, setFirewalls] = useState<Firewall[] | null>(null)
  const [shareName, setShareName] = useState('')
  const [editing, setEditing] = useState(false)
  const [sharing, setSharing] = useState(false)
  useEffect(() => {
    api.get<{ firewalls: Firewall[]; name?: string }>(share ? `/public/attack-map/${encodeURIComponent(share)}` : '/attack-map')
      .then((c) => { setFirewalls(c.firewalls); setShareName(c.name ?? '') })
      .catch((e) => { setFirewalls([]); if (share) setError((e as Error).message) })
  }, [share])
  const homes = useMemo(() => (firewalls?.length ? firewalls : [defaultFirewall()]), [firewalls])
  const sitesRef = useRef<string[]>([])
  sitesRef.current = homes.map((h) => h.site)

  // Events of the last 15 minutes for the side panels; arrows are queued
  // separately so a burst of 500 rows does not launch 500 arrows at once.
  const events = useRef<Attack[]>([])
  const queue = useRef<Attack[]>([])
  const total = useRef(0)
  const [snap, setSnap] = useState(0)

  const push = (list: Attack[]) => {
    if (!list.length) return
    events.current = [...list.reverse(), ...events.current].filter((e) => e.ts > Date.now() - WINDOW_MS).slice(0, 20000)
    total.current += list.length
    queue.current.push(...list.slice(0, 60))
    if (queue.current.length > 120) queue.current = queue.current.slice(-120)
  }

  useEffect(() => { events.current = []; queue.current = []; total.current = 0; setSnap((n) => n + 1) }, [mode])

  // Live tail
  useEffect(() => {
    if (mode !== 'live' || paused) return
    let alive = true
    let cursor = Date.now() - 60_000
    const tick = async () => {
      try {
        let list: Attack[]
        if (share) {
          const res = await api.get<{ rows: PublicRow[]; cursor: number }>(`/public/attack-map/${encodeURIComponent(share)}/live?after=${cursor}`)
          if (!alive) return
          cursor = res.cursor
          list = res.rows.map((r) => ({ id: `${r.ts}-${r.ip}-${r.port}-${Math.random()}`, ts: Date.parse(r.ts) || Date.now(), cc: r.cc.toUpperCase(), ip: r.ip, port: r.port, proto: r.proto.toUpperCase(), kind: r.kind, rule: r.rule ?? '', site: r.site }))
        } else {
          const q = new URLSearchParams({ after: String(cursor), query: LIVE_QUERY })
          const res = await api.get<{ rows: LogRow[]; cursor: number }>('/live?' + q)
          if (!alive) return
          cursor = res.cursor
          list = res.rows.map(fromRow).filter((x): x is Attack => !!x)
        }
        if (list.length) { push(list); setLastLive(Date.now()) }
        setError(undefined)
      } catch (e) { setError((e as Error).message) }
    }
    tick()
    const id = setInterval(tick, 2000)
    return () => { alive = false; clearInterval(id) }
  }, [mode, paused, share])

  // Demo generator: steady background noise plus the occasional port scan.
  useEffect(() => {
    if (mode !== 'demo' || paused) return
    let alive = true
    let timer = 0
    const loop = () => {
      if (!alive) return
      if (Math.random() < 0.035) {
        const src = demoAttack(sitesRef.current)
        for (let i = 0; i < 6 + Math.floor(Math.random() * 10); i++) setTimeout(() => alive && push([{ ...demoAttack(sitesRef.current, src), kind: 'firewall', rule: 'WAN_IN-default-D' }]), i * 90)
      } else push([demoAttack(sitesRef.current)])
      timer = window.setTimeout(loop, 40 + Math.random() * 160)
    }
    // Seed the panels so they are not empty on the first frame.
    const now = Date.now()
    push(Array.from({ length: 900 }, () => ({ ...demoAttack(sitesRef.current), ts: now - Math.random() * WINDOW_MS })).sort((a, b) => a.ts - b.ts))
    queue.current = []
    loop()
    return () => { alive = false; clearTimeout(timer) }
  }, [mode, paused])

  // Panels refresh twice a second, independent of the event rate.
  useEffect(() => {
    const id = setInterval(() => { setSnap((n) => n + 1); setClock(new Date()) }, 500)
    return () => clearInterval(id)
  }, [])

  // Fullscreen
  useEffect(() => {
    const h = () => setFull(fsElement() === rootRef.current)
    document.addEventListener('fullscreenchange', h)
    document.addEventListener('webkitfullscreenchange', h)
    const k = (e: KeyboardEvent) => {
      if ((e.target as HTMLElement).closest('input,textarea,select')) return
      if (e.key === 'f') toggleFull()
      if (e.key === ' ') { e.preventDefault(); setPaused((p) => !p) }
    }
    window.addEventListener('keydown', k)
    return () => { document.removeEventListener('fullscreenchange', h); document.removeEventListener('webkitfullscreenchange', h); window.removeEventListener('keydown', k) }
  }, [])
  const toggleFull = () => {
    if (fsElement()) fsExit()
    else if (rootRef.current) fsRequest(rootRef.current, () => setFull((f) => !f))
  }

  const stats = useMemo(() => {
    const now = Date.now()
    const list = events.current
    const perMin = list.filter((e) => e.ts > now - 60_000).length
    const byCC = new Map<string, number>(), byPort = new Map<number, number>(), ips = new Set<string>()
    let ipsHits = 0
    for (const e of list) {
      byCC.set(e.cc, (byCC.get(e.cc) ?? 0) + 1)
      if (e.port) byPort.set(e.port, (byPort.get(e.port) ?? 0) + 1)
      ips.add(e.ip)
      if (e.kind === 'ips') ipsHits++
    }
    const top = <K,>(m: Map<K, number>, n: number) => [...m].sort((a, b) => b[1] - a[1]).slice(0, n)
    // Per-minute histogram of the window for the sparkline.
    const bins = Array(15).fill(0) as number[]
    for (const e of list) { const i = Math.floor((now - e.ts) / 60_000); if (i >= 0 && i < 15) bins[14 - i]++ }
    return { perMin, total: list.length, sources: ips.size, countries: byCC.size, ipsHits, byCC, topCC: top(byCC, 7), topPorts: top(byPort, 6), bins, feed: list.slice(0, 40) }
  }, [snap]) // eslint-disable-line react-hooks/exhaustive-deps

  const quiet = !share && mode === 'live' && !paused && Date.now() - lastLive > 20_000 && !events.current.length

  return (
    <div ref={rootRef} className={cx('attack-map relative flex flex-col overflow-hidden text-slate-200', full || share ? 'fixed inset-0 z-50 h-screen w-screen' : 'h-[calc(100vh-7.5rem)] min-h-[560px] rounded-3xl ring-1 ring-[var(--border)]')}>
      {/* Header */}
      <div className="relative z-10 flex flex-wrap items-center gap-3 border-b border-white/5 px-5 py-3">
        <div className="grid size-9 place-items-center rounded-xl bg-gradient-to-br from-indigo-500/25 to-cyan-500/25 text-cyan-300 ring-1 ring-cyan-400/30"><Radar className="size-5" /></div>
        <div className="mr-auto">
          <div className="flex items-center gap-2 text-base font-semibold text-white">
            {t('Live attack map')}
            <span className={cx('inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wider', paused ? 'bg-amber-500/15 text-amber-300' : 'bg-rose-500/15 text-rose-300')}>
              <span className={cx('size-1.5 rounded-full', paused ? 'bg-amber-400' : 'bg-rose-400 pulse-dot')} />
              {paused ? t('Paused') : mode === 'demo' ? t('Demo') : t('Live')}
            </span>
          </div>
          <div className="text-xs text-slate-400">{shareName ? `${shareName} · ` : ''}{t('Blocked inbound traffic, last 15 minutes')}</div>
        </div>
        {(full || share) && <div className="hidden text-right font-mono text-2xl tabular-nums text-white/90 md:block">{time24(clock)}</div>}
        {!share && <div className="flex items-center rounded-xl bg-white/5 p-1 ring-1 ring-white/10">
          {(['live', 'demo'] as Mode[]).map((m) => (
            <button key={m} onClick={() => setMode(m)} className={cx('flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition', mode === m ? 'bg-gradient-to-r from-indigo-500 to-cyan-500 text-white shadow' : 'text-slate-300 hover:text-white')}>
              {m === 'live' ? <Radio className="size-3.5" /> : <Sparkles className="size-3.5" />}{m === 'live' ? t('Live data') : t('Demo data')}
            </button>
          ))}
        </div>}
        <button onClick={() => setPaused(!paused)} title={t('Pause (space)')} className="grid size-9 place-items-center rounded-xl bg-white/5 text-slate-200 ring-1 ring-white/10 hover:bg-white/10">
          {paused ? <Play className="size-4" /> : <Pause className="size-4" />}
        </button>
        {isAdmin && !full && (<>
          <button onClick={() => setSharing(true)} title={t('Public links')} className="grid size-9 place-items-center rounded-xl bg-white/5 text-slate-200 ring-1 ring-white/10 hover:bg-white/10">
            <Link2 className="size-4" />
          </button>
          <button onClick={() => setEditing(true)} title={t('Firewall locations')} className="grid size-9 place-items-center rounded-xl bg-white/5 text-slate-200 ring-1 ring-white/10 hover:bg-white/10">
            <Settings2 className="size-4" />
          </button>
        </>)}
        <button onClick={toggleFull} title={t('Fullscreen (F)')} className="flex h-9 items-center gap-2 rounded-xl bg-white/5 px-3 text-xs font-medium text-slate-200 ring-1 ring-white/10 hover:bg-white/10">
          {full ? <Minimize2 className="size-4" /> : <Maximize2 className="size-4" />}{full ? t('Exit fullscreen') : t('Fullscreen')}
        </button>
      </div>

      <div className="relative flex min-h-0 flex-1">
        {/* Map */}
        <div className="relative min-w-0 flex-1">
          {!countries || !firewalls ? <div className="grid h-full place-items-center"><Spinner className="size-8" /></div>
            : <MapStage countries={countries} homes={homes} queue={queue} counts={stats.byCC} paused={paused} />}

          {/* Counters */}
          <div className={cx('pointer-events-none absolute left-5 top-4 grid gap-2', full ? 'grid-cols-4' : 'grid-cols-2 xl:grid-cols-4')}>
            <Counter label={t('Blocked / min')} value={fmtNum(stats.perMin)} accent="text-rose-300" big={full} />
            <Counter label={t('Blocked (15 min)')} value={fmtNum(stats.total)} big={full} />
            <Counter label={t('Unique sources')} value={fmtNum(stats.sources)} big={full} />
            <Counter label={t('Countries')} value={fmtNum(stats.countries)} big={full} />
          </div>

          {/* Legend */}
          <div className="pointer-events-none absolute bottom-4 left-5 flex flex-wrap items-center gap-4 rounded-xl bg-slate-950/60 px-3 py-2 text-[11px] text-slate-300 ring-1 ring-white/10 backdrop-blur">
            <span className="flex items-center gap-1.5"><span className="h-0.5 w-5 rounded" style={{ background: `linear-gradient(90deg, transparent, ${KIND_COLOR.firewall})` }} />{t('Firewall block')}</span>
            <span className="flex items-center gap-1.5"><span className="h-0.5 w-5 rounded" style={{ background: `linear-gradient(90deg, transparent, ${KIND_COLOR.ips})` }} />{t('Threat stopped by IPS')}</span>
            <span className="flex items-center gap-1.5"><ShieldCheck className="size-3.5 text-cyan-300" />{t('Your firewall')}</span>
          </div>

          {quiet && (
            <div className="absolute inset-x-0 bottom-16 mx-auto w-fit max-w-md rounded-2xl bg-slate-900/80 px-4 py-3 text-center text-sm ring-1 ring-white/10 backdrop-blur">
              <div className="font-medium text-white">{t('No blocked traffic received yet')}</div>
              <div className="mt-1 text-xs text-slate-400">{t('Enable syslog for blocked traffic on the built-in firewall rules, or have a look with demo data.')}</div>
              <button onClick={() => setMode('demo')} className="mt-2 rounded-lg bg-gradient-to-r from-indigo-500 to-cyan-500 px-3 py-1.5 text-xs font-medium text-white">{t('Show demo data')}</button>
            </div>
          )}
          {firewalls && !firewalls.length && isAdmin && !full && !quiet && (
            <button onClick={() => setEditing(true)} className="absolute bottom-4 right-4 flex items-center gap-2 rounded-xl bg-slate-900/80 px-3 py-2 text-xs text-cyan-200 ring-1 ring-cyan-400/30 backdrop-blur hover:bg-slate-900">
              <ShieldCheck className="size-4" />{t('Set where your firewalls are')}
            </button>
          )}
          {error && <div className="absolute right-4 top-4 rounded-lg bg-rose-500/15 px-3 py-1.5 text-xs text-rose-200 ring-1 ring-rose-500/30">{error}</div>}
        </div>

        {/* Side panel */}
        <aside className={cx('flex shrink-0 flex-col gap-4 overflow-hidden border-l border-white/5 bg-slate-950/30 p-4 backdrop-blur', full ? 'w-[380px]' : 'w-[320px] max-lg:hidden')}>
          <Section title={t('Attacks per minute')}>
            <Spark bins={stats.bins} />
          </Section>
          <Section title={t('Top source countries')}>
            <div className="space-y-1.5">
              {stats.topCC.map(([cc, n]) => (
                <Bar key={cc} label={<><span className="mr-1.5">{flag(cc)}</span>{countryName(cc)}</>} n={n} max={stats.topCC[0]?.[1] ?? 1} color="from-rose-500 to-orange-400" />
              ))}
            </div>
          </Section>
          <Section title={t('Most targeted services')}>
            <div className="flex flex-wrap gap-1.5">
              {stats.topPorts.map(([p, n]) => (
                <span key={p} className="rounded-lg bg-white/5 px-2 py-1 text-[11px] ring-1 ring-white/10"><span className="font-semibold text-white">{service(p)}</span> <span className="text-slate-400">{p} · {fmtNum(n)}</span></span>
              ))}
            </div>
          </Section>
          <Section title={t('Live feed')} grow>
            <div className="scroll-thin -mr-2 h-full space-y-1 overflow-y-auto pr-2">
              {stats.feed.map((e) => (
                <FeedRow key={e.id} to={share ? undefined : `/logs?q=${encodeURIComponent('src_ip:' + e.ip)}`}>
                  <span className="size-1.5 shrink-0 rounded-full" style={{ background: KIND_COLOR[e.kind], boxShadow: `0 0 8px ${KIND_COLOR[e.kind]}` }} />
                  <span className="shrink-0 whitespace-nowrap font-mono text-slate-500">{time24(e.ts)}</span>
                  <span className="shrink-0">{flag(e.cc)}</span>
                  <span className="min-w-0 flex-1 truncate font-mono text-slate-200" title={e.rule}>{e.ip}</span>
                  <span className="shrink-0 rounded bg-white/5 px-1.5 py-0.5 text-slate-300">{service(e.port)}</span>
                </FeedRow>
              ))}
            </div>
          </Section>
        </aside>
      </div>
      {sharing && <ShareManager onClose={() => setSharing(false)} />}
      {editing && countries && <FirewallEditor countries={countries} value={firewalls ?? []} onClose={() => setEditing(false)} onSaved={(f) => { setFirewalls(f); setEditing(false) }} />}
    </div>
  )
}

function FirewallEditor({ countries, value, onClose, onSaved }: { countries: Country[]; value: Firewall[]; onClose: () => void; onSaved: (f: Firewall[]) => void }) {
  const toast = useToast()
  type Row = Firewall & { latS: string; lonS: string }
  const row = (f: Firewall): Row => ({ ...f, latS: f.lat || f.lon ? String(f.lat) : '', lonS: f.lat || f.lon ? String(f.lon) : '' })
  const [list, setList] = useState<Row[]>(() => (value.length ? value : [defaultFirewall()]).map(row))
  const [sites, setSites] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  useEffect(() => { api.get<string[]>('/sites').then(setSites).catch(() => {}) }, [])
  const ccOptions = useMemo(() => [...new Set(countries.map(alpha2).filter(Boolean))]
    .map((cc) => ({ value: cc, label: `${flag(cc)} ${countryName(cc)}` })).sort((a, b) => a.label.slice(5).localeCompare(b.label.slice(5))), [countries])
  const set = (i: number, p: Partial<Row>) => setList((l) => l.map((f, j) => (j === i ? { ...f, ...p } : f)))
  const num = (v: string) => (v.trim() === '' ? 0 : Number(v.trim().replace(',', '.')))
  const save = async () => {
    setBusy(true)
    try {
      const firewalls = list.map(({ latS, lonS, ...f }) => ({ ...f, lat: num(latS), lon: num(lonS) }))
      if (firewalls.some((f) => Number.isNaN(f.lat) || Number.isNaN(f.lon))) throw new Error(t('Coordinates must be numbers, e.g. 52.37 and 4.90.'))
      const res = await api.put<{ firewalls: Firewall[] }>('/settings/attack-map', { firewalls })
      toast('ok', t('Settings saved'))
      onSaved(res.firewalls)
    } catch (e) { toast('err', (e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Modal open onClose={onClose} wide title={t('Firewall locations')}
      footer={<><Button onClick={onClose}>{t('Cancel')}</Button><Button variant="primary" loading={busy} onClick={save}>{t('Save')}</Button></>}>
      <p className="mb-4 text-sm text-muted">{t('Attacks fly to the firewall of the site that logged them. Sites without their own firewall use the one for all other sites. Leave the coordinates empty to use the middle of the country.')}</p>
      <div className="space-y-3">
        {list.map((f, i) => (
          <div key={i} className="grid grid-cols-2 gap-3 rounded-2xl p-3 panel-2 md:grid-cols-[1.2fr_1fr_1.2fr_.7fr_.7fr_auto]">
            <Field label={t('Site')}>
              <Select value={f.site} onChange={(v) => set(i, { site: v })}
                options={[{ value: '', label: t('All other sites') }, ...[...new Set([...sites, f.site].filter(Boolean))].map((s) => ({ value: s, label: s }))]} />
            </Field>
            <Field label={t('Label')}><Input value={f.label} placeholder="Amsterdam" onChange={(e) => set(i, { label: e.target.value })} /></Field>
            <Field label={t('Country')}><Select value={f.country} onChange={(v) => set(i, { country: v })} options={ccOptions} /></Field>
            <Field label={t('Latitude')}><Input inputMode="decimal" value={f.latS} placeholder="52.37" onChange={(e) => set(i, { latS: e.target.value })} /></Field>
            <Field label={t('Longitude')}><Input inputMode="decimal" value={f.lonS} placeholder="4.90" onChange={(e) => set(i, { lonS: e.target.value })} /></Field>
            <div className="flex items-end"><Button variant="ghost" onClick={() => setList((l) => l.filter((_, j) => j !== i))} icon={<Trash2 className="size-4" />} aria-label={t('Remove')} /></div>
          </div>
        ))}
      </div>
      <Button className="mt-3" onClick={() => setList((l) => [...l, row({ ...defaultFirewall(), site: sites.find((s) => !l.some((f) => f.site === s)) ?? '' })])} icon={<Plus className="size-4" />}>{t('Add firewall')}</Button>
    </Modal>
  )
}

function FeedRow({ to, children }: { to?: string; children: React.ReactNode }) {
  const c = 'feed-row flex items-center gap-2 rounded-lg px-2 py-1.5 text-[11px]'
  return to ? <Link to={to} className={cx(c, 'hover:bg-white/5')}>{children}</Link> : <div className={c}>{children}</div>
}

interface Share { id: string; name: string; token: string; sites: string[]; created: number; created_by: string }

function ShareManager({ onClose }: { onClose: () => void }) {
  const toast = useToast()
  const [list, setList] = useState<Share[] | null>(null)
  const [sites, setSites] = useState<string[]>([])
  const [name, setName] = useState('')
  const [pick, setPick] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [copied, setCopied] = useState('')
  const load = () => api.get<Share[]>('/settings/attack-map/shares').then(setList).catch((e) => toast('err', (e as Error).message))
  useEffect(() => { load(); api.get<string[]>('/sites').then(setSites).catch(() => {}) }, []) // eslint-disable-line react-hooks/exhaustive-deps
  const url = (s: Share) => `${window.location.origin}/public/attack-map/${s.token}`
  const create = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    try {
      await api.post('/settings/attack-map/shares', { name, sites: pick })
      setName(''); setPick([]); load()
    } catch (err) { toast('err', (err as Error).message) } finally { setBusy(false) }
  }
  const revoke = async (s: Share) => {
    if (!confirm(t('Revoke "{name}"? The link stops working immediately.', { name: s.name }))) return
    try { await api.del(`/settings/attack-map/shares/${s.id}`); load() } catch (err) { toast('err', (err as Error).message) }
  }
  const copy = async (s: Share) => {
    try { await navigator.clipboard.writeText(url(s)); setCopied(s.id); setTimeout(() => setCopied(''), 1500) } catch { /* ignore */ }
  }
  return (
    <Modal open onClose={onClose} wide title={t('Public links')} footer={<Button onClick={onClose}>{t('Close')}</Button>}>
      <p className="mb-4 text-sm text-muted">{t('Publish the attack map on its own page, for example on a TV or a lobby screen, without signing in. Anyone with the link sees the map, so revoke a link you no longer use. Public pages do not show site names, internal addresses or firewall rule names.')}</p>
      <form onSubmit={create} className="mb-4 space-y-3 rounded-2xl p-3 panel-2">
        <div className="flex flex-wrap items-end gap-3">
          <Field label={t('Name')} className="min-w-56 flex-1"><Input value={name} placeholder={t('Reception TV')} onChange={(e) => setName(e.target.value)} /></Field>
          <Button variant="primary" loading={busy} disabled={!name.trim()} icon={<Plus className="size-4" />}>{t('Create link')}</Button>
        </div>
        {sites.length > 0 && (
          <div>
            <div className="mb-1.5 text-xs text-muted">{t('Sites (none selected = all sites)')}</div>
            <div className="flex flex-wrap gap-1.5">
              {sites.map((x) => (
                <button type="button" key={x} onClick={() => setPick((p) => (p.includes(x) ? p.filter((y) => y !== x) : [...p, x]))}
                  className={cx('rounded-lg px-2.5 py-1 text-xs ring-1', pick.includes(x) ? 'bg-indigo-500/20 text-indigo-200 ring-indigo-400/50' : 'ring-[var(--border)] hover:ring-indigo-400/40')}>{x}</button>
              ))}
            </div>
          </div>
        )}
      </form>
      {!list ? <Spinner /> : !list.length ? <div className="py-6 text-center text-sm text-muted">{t('No public links yet.')}</div> : (
        <div className="space-y-2">
          {list.map((s) => (
            <div key={s.id} className="rounded-2xl p-3 ring-1 ring-[var(--border)]">
              <div className="flex flex-wrap items-center gap-2">
                <div className="mr-auto min-w-0">
                  <div className="font-medium">{s.name}</div>
                  <div className="text-xs text-muted">{s.sites.length ? s.sites.join(', ') : t('All sites')} · {t('created by {user} on {date}', { user: s.created_by, date: new Date(s.created * 1000).toLocaleDateString() })}</div>
                </div>
                <a href={url(s)} target="_blank" rel="noreferrer" className="text-xs text-indigo-400 hover:underline">{t('Open')}</a>
                <Button onClick={() => copy(s)} icon={copied === s.id ? <Check className="size-4" /> : <Copy className="size-4" />}>{copied === s.id ? t('Copied') : t('Copy link')}</Button>
                <Button variant="danger" onClick={() => revoke(s)} icon={<Trash2 className="size-4" />}>{t('Revoke')}</Button>
              </div>
              <div className="mt-2 truncate rounded-lg px-2 py-1 font-mono text-[11px] panel-2">{url(s)}</div>
            </div>
          ))}
        </div>
      )}
    </Modal>
  )
}

function Counter({ label, value, accent, big }: { label: string; value: string; accent?: string; big?: boolean }) {
  return (
    <div className="rounded-2xl bg-slate-950/55 px-4 py-2.5 ring-1 ring-white/10 backdrop-blur">
      <div className="text-[10px] font-semibold uppercase tracking-widest text-slate-400">{label}</div>
      <div className={cx('font-semibold tabular-nums text-white', big ? 'text-3xl' : 'text-xl', accent)}>{value}</div>
    </div>
  )
}

function Section({ title, children, grow }: { title: string; children: React.ReactNode; grow?: boolean }) {
  return (
    <div className={cx(grow && 'flex min-h-0 flex-1 flex-col')}>
      <div className="mb-2 text-[10px] font-semibold uppercase tracking-widest text-slate-400">{title}</div>
      <div className={cx(grow && 'min-h-0 flex-1')}>{children}</div>
    </div>
  )
}

function Bar({ label, n, max, color }: { label: React.ReactNode; n: number; max: number; color: string }) {
  return (
    <div className="text-xs">
      <div className="mb-0.5 flex justify-between"><span className="truncate">{label}</span><span className="tabular-nums text-slate-400">{fmtNum(n)}</span></div>
      <div className="h-1.5 overflow-hidden rounded-full bg-white/5"><div className={cx('h-full rounded-full bg-gradient-to-r transition-all duration-500', color)} style={{ width: `${(100 * n) / max}%` }} /></div>
    </div>
  )
}

function Spark({ bins }: { bins: number[] }) {
  const max = Math.max(1, ...bins)
  return (
    <div className="flex h-14 items-end gap-1">
      {bins.map((b, i) => (
        <div key={i} className="flex-1 rounded-t bg-gradient-to-t from-indigo-500/60 to-cyan-400/80 transition-all duration-500" style={{ height: `${Math.max(4, (100 * b) / max)}%`, opacity: i === bins.length - 1 ? 1 : 0.75 }} />
      ))}
    </div>
  )
}

// ---------------------------------------------------------------- map + animation

interface View { k: number; x: number; y: number }
const MAX_ZOOM = 8

interface Flight { a: Attack; home: number; hc: [number, number]; p0: [number, number]; c: [number, number]; p1: [number, number]; start: number; dur: number }
interface Impact { x: number; y: number; start: number; color: string }
interface Ping { x: number; y: number; start: number; color: string }

function MapStage({ countries, homes, queue, counts, paused }: {
  countries: Country[]; homes: Firewall[]; queue: React.MutableRefObject<Attack[]>; counts: Map<string, number>; paused: boolean
}) {
  const wrap = useRef<HTMLDivElement>(null)
  const canvas = useRef<HTMLCanvasElement>(null)
  const [box, setBox] = useState({ w: W, h: H, x: 0, y: 0, sc: 1 })
  const [hover, setHover] = useState<{ cc: string; x: number; y: number } | null>(null)

  const projection = useMemo(() => geoNaturalEarth1().fitExtent([[10, 30], [W - 10, H - 10]], { type: 'FeatureCollection', features: countries }), [countries])
  const path = useMemo(() => geoPath(projection), [projection])
  const centroids = useMemo(() => new Map(countries.map((c) => [alpha2(c), mainCentroid(c)])), [countries])
  const homeXY = useMemo(() => homes.map((h) => {
    const ll: [number, number] = h.lat || h.lon ? [h.lon, h.lat] : centroids.get(h.country) ?? [4.9, 52.37]
    return (projection(ll) ?? [W / 2, H / 2]) as [number, number]
  }), [projection, centroids, homes])
  const homeIndex = useMemo(() => {
    const m = new Map(homes.map((h, i) => [h.site, i]))
    return (site: string) => m.get(site) ?? m.get('') ?? 0
  }, [homes])
  const max = Math.max(1, ...counts.values())

  // The W×H stage is fitted (letterboxed) into the container; the canvas
  // and SVG cover the whole container so a zoomed map uses all of it.
  useEffect(() => {
    const el = wrap.current
    if (!el) return
    const fit = () => {
      const { width, height } = el.getBoundingClientRect()
      const s = Math.min(width / W, height / H)
      setBox({ w: width, h: height, x: (width - W * s) / 2, y: (height - H * s) / 2, sc: s || 1 })
    }
    // Engines before Chrome 64 (Tizen 4 and 5 signage players) have no
    // ResizeObserver; window resizes are all that changes the size there.
    if (typeof ResizeObserver === 'undefined') {
      fit()
      window.addEventListener('resize', fit)
      return () => window.removeEventListener('resize', fit)
    }
    const ro = new ResizeObserver(fit)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  const boxRef = useRef(box)
  boxRef.current = box
  const pausedRef = useRef(paused)
  pausedRef.current = paused

  // Zoom: a stage point p is drawn at p * k + (x, y).
  const [view, setView] = useState<View>({ k: 1, x: 0, y: 0 })
  const viewRef = useRef(view)
  viewRef.current = view
  // Keep the map filling the container: centred while it is smaller, and
  // no empty margin on a side while it is larger.
  const clampView = (v: View): View => {
    const k = Math.min(MAX_ZOOM, Math.max(1, v.k))
    const b = boxRef.current
    const axis = (pos: number, size: number, cont: number, off: number) =>
      size * k <= cont ? (cont - size * k) / 2 - off : Math.min(-off, Math.max(cont - size * k - off, pos))
    return { k, x: axis(v.x, W, b.w / b.sc, b.x / b.sc), y: axis(v.y, H, b.h / b.sc, b.y / b.sc) }
  }
  // Zoom by factor f around stage point (px, py), which stays in place.
  const zoomAt = (f: number, px: number, py: number) => setView((v) => {
    const k = Math.min(MAX_ZOOM, Math.max(1, v.k * f))
    return clampView({ k, x: px - ((px - v.x) / v.k) * k, y: py - ((py - v.y) / v.k) * k })
  })
  const toStage = (clientX: number, clientY: number): [number, number] => {
    const r = wrap.current!.getBoundingClientRect()
    return [(clientX - r.left - box.x) / box.sc, (clientY - r.top - box.y) / box.sc]
  }
  useEffect(() => {
    const el = wrap.current
    if (!el) return
    const wheel = (e: WheelEvent) => {
      e.preventDefault()
      const r = el.getBoundingClientRect(), b = boxRef.current, sc = b.sc
      zoomAt(Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0025)), (e.clientX - r.left - b.x) / sc, (e.clientY - r.top - b.y) / sc)
    }
    el.addEventListener('wheel', wheel, { passive: false })
    return () => el.removeEventListener('wheel', wheel)
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  // Drag to pan, two fingers to pinch.
  const pointers = useRef(new Map<number, [number, number]>())
  const gesture = useRef<{ dist: number } | null>(null)
  const onPointerDown = (e: React.PointerEvent) => {
    if (e.button !== 0) return
    ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
    pointers.current.set(e.pointerId, [e.clientX, e.clientY])
    gesture.current = null
  }
  const onPointerMove = (e: React.PointerEvent) => {
    const prev = pointers.current.get(e.pointerId)
    if (!prev) return
    pointers.current.set(e.pointerId, [e.clientX, e.clientY])
    const sc = box.sc
    if (pointers.current.size === 1) {
      setView((v) => clampView({ ...v, x: v.x + (e.clientX - prev[0]) / sc, y: v.y + (e.clientY - prev[1]) / sc }))
    } else if (pointers.current.size === 2) {
      const [a, b] = [...pointers.current.values()]
      const dist = Math.hypot(a[0] - b[0], a[1] - b[1])
      if (gesture.current) {
        const [mx, my] = toStage((a[0] + b[0]) / 2, (a[1] + b[1]) / 2)
        zoomAt(dist / gesture.current.dist, mx, my)
      }
      gesture.current = { dist }
    }
  }
  const onPointerUp = (e: React.PointerEvent) => { pointers.current.delete(e.pointerId); gesture.current = null }
  const zoomCenter = (f: number) => setView((v) => {
    const k = Math.min(MAX_ZOOM, Math.max(1, v.k * f))
    return clampView({ k, x: W / 2 - ((W / 2 - v.x) / v.k) * k, y: H / 2 - ((H / 2 - v.y) / v.k) * k })
  })

  useEffect(() => {
    const cv = canvas.current
    if (!cv) return
    const dpr = window.devicePixelRatio || 1
    cv.width = box.w * dpr; cv.height = box.h * dpr
    const ctx = cv.getContext('2d')!
    const s = box.sc * dpr, ox = box.x * dpr, oy = box.y * dpr
    const flights: Flight[] = []
    const impacts: Impact[] = []
    const pings: Ping[] = []
    let lastLaunch = 0
    const heat = homeXY.map(() => 0)
    let raf = 0
    const R = 16 // shield radius in stage units

    const launch = (a: Attack, now: number) => {
      const ll = centroids.get(a.cc)
      if (!ll) return
      const [jx, jy] = jitter(a.ip)
      const src = projection([ll[0] + jx, ll[1] + jy])
      if (!src) return
      const hi = homeIndex(a.site)
      const [hx, hy] = homeXY[hi]
      const dx = hx - src[0], dy = hy - src[1]
      const d = Math.hypot(dx, dy)
      if (d < R * 1.5) { impacts.push({ x: hx, y: hy, start: now, color: KIND_COLOR[a.kind] }); heat[hi] = Math.min(1, heat[hi] + 0.25); return }
      // Control point lifted perpendicular to the line, always "upwards".
      let nx = -dy / d, ny = dx / d
      if (ny > 0) { nx = -nx; ny = -ny }
      const lift = Math.min(160, d * 0.32)
      const c: [number, number] = [(src[0] + hx) / 2 + nx * lift, (src[1] + hy) / 2 + ny * lift]
      // Stop on the shield edge instead of the centre.
      const ux = hx - c[0], uy = hy - c[1], ul = Math.hypot(ux, uy)
      const p1: [number, number] = [hx - (ux / ul) * R, hy - (uy / ul) * R]
      flights.push({ a, home: hi, hc: [hx, hy], p0: src, c, p1, start: now, dur: 1500 + d * 3 })
      pings.push({ x: src[0], y: src[1], start: now, color: KIND_COLOR[a.kind] })
    }

    const bez = (f: Flight, t: number): [number, number] => {
      const u = 1 - t
      return [u * u * f.p0[0] + 2 * u * t * f.c[0] + t * t * f.p1[0], u * u * f.p0[1] + 2 * u * t * f.c[1] + t * t * f.p1[1]]
    }
    const rgba = (hex: string, a: number) => {
      const n = parseInt(hex.slice(1), 16)
      return `rgba(${n >> 16},${(n >> 8) & 255},${n & 255},${a})`
    }
    const ease = (t: number) => 1 - Math.pow(1 - t, 2.2)

    const frame = (now: number) => {
      raf = requestAnimationFrame(frame)
      if (pausedRef.current) return
      // Release queued attacks at a steady rate, faster when the queue grows.
      const gap = Math.max(20, 140 - queue.current.length * 4)
      if (queue.current.length && now - lastLaunch > gap && flights.length < 90) {
        launch(queue.current.shift()!, now); lastLaunch = now
      }

      ctx.setTransform(1, 0, 0, 1, 0, 0)
      ctx.clearRect(0, 0, cv.width, cv.height)
      const z = viewRef.current
      ctx.setTransform(s * z.k, 0, 0, s * z.k, ox + s * z.x, oy + s * z.y)
      // Marks keep their size on screen while zooming.
      const u = 1 / z.k
      ctx.globalCompositeOperation = 'lighter'

      // Source pings
      for (let i = pings.length - 1; i >= 0; i--) {
        const p = pings[i], k = (now - p.start) / 900
        if (k >= 1) { pings.splice(i, 1); continue }
        ctx.beginPath(); ctx.arc(p.x, p.y, (2 + k * 9) * u, 0, Math.PI * 2)
        ctx.strokeStyle = rgba(p.color, 0.7 * (1 - k)); ctx.lineWidth = 1.2 * u; ctx.stroke()
        ctx.beginPath(); ctx.arc(p.x, p.y, 1.8 * u, 0, Math.PI * 2); ctx.fillStyle = rgba(p.color, 1 - k); ctx.fill()
      }

      // Flights
      for (let i = flights.length - 1; i >= 0; i--) {
        const f = flights[i]
        const raw = (now - f.start) / f.dur
        const col = KIND_COLOR[f.a.kind]
        if (raw >= 1) {
          flights.splice(i, 1)
          impacts.push({ x: f.p1[0], y: f.p1[1], start: now, color: col })
          heat[f.home] = Math.min(1, heat[f.home] + 0.18)
          continue
        }
        // End on the shield edge, whose size depends on the zoom.
        const ex = f.hc[0] - f.c[0], ey = f.hc[1] - f.c[1], el = Math.hypot(ex, ey) || 1
        f.p1 = [f.hc[0] - (ex / el) * R * u, f.hc[1] - (ey / el) * R * u]
        const t = ease(raw)
        // Faint full route
        ctx.beginPath(); ctx.moveTo(f.p0[0], f.p0[1]); ctx.quadraticCurveTo(f.c[0], f.c[1], f.p1[0], f.p1[1])
        ctx.strokeStyle = rgba(col, 0.07); ctx.lineWidth = 0.8 * u; ctx.stroke()
        // Tail: segments with rising opacity and width
        const tail = 0.28, steps = 14, t0 = Math.max(0, t - tail)
        let prev = bez(f, t0)
        for (let j = 1; j <= steps; j++) {
          const tj = t0 + ((t - t0) * j) / steps
          const p = bez(f, tj)
          const k = j / steps
          ctx.beginPath(); ctx.moveTo(prev[0], prev[1]); ctx.lineTo(p[0], p[1])
          ctx.strokeStyle = rgba(col, 0.85 * k * k); ctx.lineWidth = (0.4 + 1.8 * k) * u; ctx.lineCap = 'round'; ctx.stroke()
          prev = p
        }
        // Arrow head along the tangent
        const [x, y] = bez(f, t)
        const [x2, y2] = bez(f, Math.max(0, t - 0.01))
        const ang = Math.atan2(y - y2, x - x2)
        ctx.save(); ctx.translate(x, y); ctx.rotate(ang)
        ctx.shadowColor = col; ctx.shadowBlur = 10 * s
        ctx.scale(u, u); ctx.beginPath(); ctx.moveTo(4.5, 0); ctx.lineTo(-3, -2.8); ctx.lineTo(-1.6, 0); ctx.lineTo(-3, 2.8); ctx.closePath()
        ctx.fillStyle = rgba('#ffffff', 0.95); ctx.fill()
        ctx.restore()
      }

      // Impacts on the shield: a ring and a few sparks bouncing off.
      for (let i = impacts.length - 1; i >= 0; i--) {
        const m = impacts[i], k = (now - m.start) / 700
        if (k >= 1) { impacts.splice(i, 1); continue }
        ctx.beginPath(); ctx.arc(m.x, m.y, (2 + k * 10) * u, 0, Math.PI * 2)
        ctx.strokeStyle = rgba(m.color, 0.9 * (1 - k)); ctx.lineWidth = (1.5 * (1 - k) + 0.3) * u; ctx.stroke()
        for (let j = 0; j < 4; j++) {
          const a = (j / 4) * Math.PI * 2 + m.start
          ctx.beginPath(); ctx.arc(m.x + Math.cos(a) * k * 12 * u, m.y + Math.sin(a) * k * 12 * u, 0.9 * (1 - k) * u, 0, Math.PI * 2)
          ctx.fillStyle = rgba(m.color, 1 - k); ctx.fill()
        }
      }

      // Shield around the firewall: steady rings, brighter while under fire.
      const pulse = (now % 2400) / 2400
      homeXY.forEach(([hx, hy], i) => {
        const h = (heat[i] *= 0.965)
        ctx.beginPath(); ctx.arc(hx, hy, (R + pulse * 22) * u, 0, Math.PI * 2)
        ctx.strokeStyle = rgba(SHIELD, 0.35 * (1 - pulse)); ctx.lineWidth = u; ctx.stroke()
        const g = ctx.createRadialGradient(hx, hy, 0, hx, hy, (R + 6) * u)
        g.addColorStop(0, rgba(SHIELD, 0.05 + h * 0.15)); g.addColorStop(0.75, rgba(SHIELD, 0.12 + h * 0.35)); g.addColorStop(1, rgba(SHIELD, 0))
        ctx.beginPath(); ctx.arc(hx, hy, (R + 6) * u, 0, Math.PI * 2); ctx.fillStyle = g; ctx.fill()
        ctx.beginPath(); ctx.arc(hx, hy, R * u, 0, Math.PI * 2)
        ctx.strokeStyle = rgba(SHIELD, 0.55 + h * 0.45); ctx.lineWidth = (1.2 + h * 1.5) * u
        ctx.shadowColor = SHIELD; ctx.shadowBlur = (6 + h * 18) * s; ctx.stroke(); ctx.shadowBlur = 0
      })
    }
    raf = requestAnimationFrame(frame)
    return () => cancelAnimationFrame(raf)
  }, [box, projection, centroids, homeXY, homeIndex, queue])

  const heatOpacity = (n: number) => (n ? 0.03 + 0.32 * Math.pow(Math.log(n + 1) / Math.log(max + 1), 2) : 0)
  const graticule = useMemo(() => path(geoGraticule10()) ?? '', [path])

  return (
    <div ref={wrap} className={cx('absolute inset-0 touch-none select-none', view.k > 1 && 'cursor-grab active:cursor-grabbing')} onMouseLeave={() => setHover(null)}
      onPointerDown={onPointerDown} onPointerMove={onPointerMove} onPointerUp={onPointerUp} onPointerCancel={onPointerUp}
      onDoubleClick={(e) => { const [x, y] = toStage(e.clientX, e.clientY); zoomAt(2, x, y) }}>
      <div className="absolute inset-0 overflow-hidden">
        <svg viewBox={`${-box.x / box.sc} ${-box.y / box.sc} ${box.w / box.sc} ${box.h / box.sc}`} className="absolute inset-0 h-full w-full">
          <defs>
            <radialGradient id="am-glow" cx="50%" cy="45%" r="65%">
              <stop offset="0%" stopColor="#1e293b" stopOpacity="0.55" />
              <stop offset="100%" stopColor="#020617" stopOpacity="0" />
            </radialGradient>
          </defs>
          <rect width={W} height={H} fill="url(#am-glow)" />
          <g transform={`translate(${view.x} ${view.y}) scale(${view.k})`}>
          <path d={graticule} fill="none" stroke="#38bdf8" strokeOpacity={0.05} strokeWidth={0.5} vectorEffect="non-scaling-stroke" />
          {countries.map((c, i) => {
            const cc = alpha2(c)
            const n = counts.get(cc) ?? 0
            const d = path(c) ?? ''
            return (
              <g key={i} onMouseMove={(e) => {
                const r = wrap.current!.getBoundingClientRect()
                setHover({ cc, x: e.clientX - r.left, y: e.clientY - r.top })
              }}>
                <path d={d} fill="#1b2438" stroke="#2c3a55" strokeWidth={0.45 * box.sc} vectorEffect="non-scaling-stroke" />
                {n > 0 && <path d={d} fill="#f43f5e" fillOpacity={heatOpacity(n)} stroke="#fb7185" strokeOpacity={0.25} strokeWidth={0.45 * box.sc} vectorEffect="non-scaling-stroke" className="transition-[fill-opacity] duration-700" />}
              </g>
            )
          })}
          </g>
        </svg>
        <canvas ref={canvas} className="pointer-events-none absolute inset-0 h-full w-full" />
        {/* Firewall markers */}
        {homes.map((h, i) => (
          <div key={i} className="pointer-events-none absolute -translate-x-1/2 -translate-y-1/2" style={{ left: box.x + (homeXY[i][0] * view.k + view.x) * box.sc, top: box.y + (homeXY[i][1] * view.k + view.y) * box.sc }}>
            <div className="grid size-6 place-items-center rounded-full bg-slate-950/90 text-cyan-300 ring-1 ring-cyan-400/60"><ShieldCheck className="size-3.5" /></div>
            <div className="absolute left-[calc(100%+18px)] top-1/2 -translate-y-1/2 whitespace-nowrap rounded-md bg-slate-950/80 px-2 py-0.5 text-[10px] font-medium text-cyan-200 ring-1 ring-cyan-400/30">
              {flag(h.country)} {h.label || h.site || countryName(h.country)}
            </div>
          </div>
        ))}
      </div>
      {/* Zoom controls */}
      <div className="absolute bottom-4 right-4 z-10 flex flex-col overflow-hidden rounded-xl bg-slate-950/70 ring-1 ring-white/10 backdrop-blur" onPointerDown={(e) => e.stopPropagation()} onDoubleClick={(e) => e.stopPropagation()}>
        <button onClick={() => zoomCenter(1.6)} disabled={view.k >= MAX_ZOOM} title={t('Zoom in')} className="grid size-9 place-items-center text-slate-200 hover:bg-white/10 disabled:opacity-40"><Plus className="size-4" /></button>
        <button onClick={() => zoomCenter(1 / 1.6)} disabled={view.k <= 1} title={t('Zoom out')} className="grid size-9 place-items-center border-t border-white/10 text-slate-200 hover:bg-white/10 disabled:opacity-40"><Minus className="size-4" /></button>
        <button onClick={() => setView({ k: 1, x: 0, y: 0 })} disabled={view.k <= 1} title={t('Reset zoom')} className="grid size-9 place-items-center border-t border-white/10 text-slate-200 hover:bg-white/10 disabled:opacity-40"><RotateCcw className="size-3.5" /></button>
      </div>
      {hover?.cc && (
        <div className="pointer-events-none absolute z-10 rounded-xl bg-slate-900/95 px-3 py-2 text-xs shadow-xl ring-1 ring-white/10" style={{ left: hover.x + 14, top: hover.y + 14 }}>
          <div className="font-medium text-white">{flag(hover.cc)} {countryName(hover.cc)}</div>
          <div className="tabular-nums text-slate-400">{t('{n} blocked', { n: fmtNum(counts.get(hover.cc) ?? 0) })}</div>
        </div>
      )}
    </div>
  )
}
