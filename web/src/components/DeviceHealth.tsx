// SPDX-License-Identifier: AGPL-3.0-or-later

import { useMemo } from 'react'
import { Area, AreaChart, CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../api'
import { Modal, Spinner, useAsync } from './ui'
import { chartInk, fmtDuration, fmtTime } from '../lib/format'
import { locale, t } from '../i18n'

export interface DeviceStat {
  ts: string; site: string; device_mac: string; device_name: string; model: string; uptime: number
  cpu: number; mem: number; load1: number; load5: number; load15: number; tx_bps: number; rx_bps: number; radio_retries?: Record<string, number>
}

export function fmtBps(v: number) {
  const u = ['bit/s', 'kbit/s', 'Mbit/s', 'Gbit/s']
  let i = 0
  while (v >= 1000 && i < u.length - 1) { v /= 1000; i++ }
  return `${v.toFixed(v < 10 && i ? 1 : 0)} ${u[i]}`
}

const tone = (v: number) => (v >= 90 ? '#ef4444' : v >= 75 ? '#f59e0b' : '#10b981')

function Meter({ label, v }: { label: string; v: number }) {
  return (
    <div className="flex items-center gap-1.5" title={`${label} ${v.toFixed(0)}%`}>
      <span className="w-8 text-[10px] uppercase text-muted">{label}</span>
      <span className="h-1.5 w-14 overflow-hidden rounded-full bg-[var(--panel-2)]">
        <span className="block h-full rounded-full" style={{ width: `${Math.min(100, Math.max(2, v))}%`, background: tone(v) }} />
      </span>
      <span className="w-8 text-right text-[11px] tabular-nums">{v.toFixed(0)}%</span>
    </div>
  )
}

/** Compact CPU and memory meters for a table cell. */
export function HealthCell({ s, onClick }: { s?: DeviceStat; onClick: () => void }) {
  if (!s) return <span className="text-xs text-muted">–</span>
  return (
    <button onClick={(e) => { e.stopPropagation(); onClick() }} className="cursor-pointer space-y-0.5 rounded-lg p-1 text-left hover:bg-[var(--panel)]"
      title={`${t('Uptime')} ${fmtDuration(s.uptime)} · ↑ ${fmtBps(s.tx_bps)} ↓ ${fmtBps(s.rx_bps)}`}>
      <Meter label="CPU" v={s.cpu} />
      <Meter label={t('Mem')} v={s.mem} />
    </button>
  )
}

/** History of one device: CPU, memory and uplink throughput. */
export function HealthModal({ s, onClose }: { s: DeviceStat; onClose: () => void }) {
  const to = useMemo(() => new Date(), [])
  const from = useMemo(() => new Date(to.getTime() - 24 * 3600e3), [to])
  const { data } = useAsync(() => api.get<{ samples: DeviceStat[] }>(`/device-stats/${encodeURIComponent(s.device_mac)}?` + new URLSearchParams({
    from: from.toISOString().replace(/\.\d+Z$/, 'Z'), to: to.toISOString().replace(/\.\d+Z$/, 'Z'),
  })), [s.device_mac])
  const ink = chartInk()
  const rows = (data?.samples ?? []).map((x) => ({ t: new Date(x.ts).getTime(), cpu: x.cpu, mem: x.mem, tx: x.tx_bps, rx: x.rx_bps }))
  const axis = { stroke: ink.axis, fontSize: 11, tickLine: false }
  const time = (v: number) => new Date(v).toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
  return (
    <Modal open onClose={onClose} wide title={<>{s.device_name || s.device_mac} <span className="ml-2 text-sm font-normal text-muted">{s.model} · {t('last 24 hours')}</span></>}>
      <div className="mb-4 grid grid-cols-2 gap-3 text-sm md:grid-cols-4">
        {[
          [t('CPU'), `${s.cpu.toFixed(0)}%`], [t('Memory'), `${s.mem.toFixed(0)}%`], [t('Uptime'), fmtDuration(s.uptime)], [t('Load'), `${s.load1.toFixed(2)} / ${s.load5.toFixed(2)} / ${s.load15.toFixed(2)}`],
        ].map(([k, v]) => <div key={k} className="rounded-xl bg-[var(--panel-2)] px-3 py-2"><div className="text-[11px] uppercase text-muted">{k}</div><div className="font-semibold tabular-nums">{v}</div></div>)}
      </div>
      {!data ? <div className="grid place-items-center py-16"><Spinner /></div> : (
        <div className="space-y-5">
          <div>
            <div className="mb-1 text-xs font-medium text-muted">{t('CPU and memory')}</div>
            <div className="h-44"><ResponsiveContainer>
              <LineChart data={rows}>
                <CartesianGrid stroke={ink.grid} vertical={false} />
                <XAxis dataKey="t" type="number" scale="time" domain={['dataMin', 'dataMax']} tickFormatter={time} {...axis} />
                <YAxis domain={[0, 100]} unit="%" width={44} {...axis} axisLine={false} />
                <Tooltip contentStyle={{ background: ink.tip, border: 'none', borderRadius: 12, fontSize: 12 }} labelFormatter={(v) => fmtTime(v as number)}
                  formatter={(v, k) => [`${(v as number).toFixed(1)}%`, k === 'cpu' ? 'CPU' : t('Memory')]} />
                <Line type="monotone" dataKey="cpu" stroke="#6366f1" strokeWidth={2} dot={false} isAnimationActive={false} />
                <Line type="monotone" dataKey="mem" stroke="#10b981" strokeWidth={2} dot={false} isAnimationActive={false} />
              </LineChart>
            </ResponsiveContainer></div>
          </div>
          <div>
            <div className="mb-1 text-xs font-medium text-muted">{t('Uplink throughput')}</div>
            <div className="h-44"><ResponsiveContainer>
              <AreaChart data={rows}>
                <CartesianGrid stroke={ink.grid} vertical={false} />
                <XAxis dataKey="t" type="number" scale="time" domain={['dataMin', 'dataMax']} tickFormatter={time} {...axis} />
                <YAxis width={80} tickFormatter={(v: number) => fmtBps(v)} {...axis} axisLine={false} />
                <Tooltip contentStyle={{ background: ink.tip, border: 'none', borderRadius: 12, fontSize: 12 }} labelFormatter={(v) => fmtTime(v as number)}
                  formatter={(v, k) => [fmtBps(v as number), k === 'rx' ? t('Download') : t('Upload')]} />
                <Area type="monotone" dataKey="rx" stroke="#0ea5e9" fill="#0ea5e9" fillOpacity={0.18} strokeWidth={2} isAnimationActive={false} />
                <Area type="monotone" dataKey="tx" stroke="#f59e0b" fill="#f59e0b" fillOpacity={0.12} strokeWidth={2} isAnimationActive={false} />
              </AreaChart>
            </ResponsiveContainer></div>
          </div>
          {s.radio_retries && Object.keys(s.radio_retries).length > 0 && (
            <div className="flex flex-wrap gap-2 text-xs">
              {Object.entries(s.radio_retries).map(([f, v]) => <span key={f} className="rounded-lg bg-[var(--panel-2)] px-2 py-1">{t('{f} GHz retries', { f })}: <b className="tabular-nums">{v.toFixed(1)}%</b></span>)}
            </div>
          )}
        </div>
      )}
    </Modal>
  )
}
