// SPDX-License-Identifier: AGPL-3.0-or-later

import { useMemo, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { Area, AreaChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { ArrowDownLeft, ArrowLeftRight, ArrowUpRight, Waypoints, X, Download, Upload, Layers, Users, Globe2, Plug, Building2, Settings2 } from 'lucide-react'
import { api } from '../api'
import { Badge, Button, Card, Empty, PageHeader, Spinner, Stat, useAsync } from '../components/ui'
import { RangePicker, RefreshButton, SiteFilter, toRange, useUrlState } from '../components/Filters'
import { chartInk, fmtBytes, fmtNum, fmtTime } from '../lib/format'
import { countryName, flag } from '../lib/countries'
import { locale, t } from '../i18n'
import { useAuth } from '../App'

interface Top { key: string; label?: string; extra?: string; bytes: number; packets: number; flows: number }
interface Point { t: string; in: number; out: number }
interface Summary { bytes: number; packets: number; flows: number; step: number; series: Point[]; clients: Top[]; remotes: Top[]; ports: Top[]; countries: Top[]; orgs: Top[] }
interface FlowRow {
  ts: string; site: string; src_ip: string; dst_ip: string; proto: string; bytes: number; packets: number; direction: string
  client_ip: string; client_mac: string; client_name: string; remote_ip: string; remote_port: number; remote_country: string; remote_org: string; sampling: number
}

// Well-known services, so top ports read as names.
const services: Record<string, string> = {
  '443/tcp': 'HTTPS', '443/udp': 'QUIC', '80/tcp': 'HTTP', '53/udp': 'DNS', '53/tcp': 'DNS', '853/tcp': 'DNS over TLS', '123/udp': 'NTP', '22/tcp': 'SSH',
  '993/tcp': 'IMAPS', '587/tcp': 'SMTP', '465/tcp': 'SMTPS', '5223/tcp': 'Apple push', '3478/udp': 'STUN', '1194/udp': 'OpenVPN', '51820/udp': 'WireGuard',
  '500/udp': 'IKE', '4500/udp': 'IPsec NAT-T', '3389/tcp': 'RDP', '8883/tcp': 'MQTT', '5228/tcp': 'Google push', '1935/tcp': 'RTMP', '5060/udp': 'SIP',
}
const serviceName = (k: string) => services[k] ?? ''

const bps = (bytes: number, step: number) => (bytes * 8) / Math.max(step, 1)
function fmtRate(v: number) {
  const u = ['bit/s', 'kbit/s', 'Mbit/s', 'Gbit/s', 'Tbit/s']
  let i = 0
  while (v >= 1000 && i < u.length - 1) { v /= 1000; i++ }
  return `${v.toFixed(v < 10 && i ? 1 : 0)} ${u[i]}`
}

function ByteList({ items, label, onPick, empty }: { items: Top[]; label: (x: Top) => ReactNode; onPick?: (x: Top) => void; empty?: string }) {
  if (!items.length) return <p className="py-6 text-center text-sm text-muted">{empty ?? t('No data')}</p>
  const max = Math.max(...items.map((i) => i.bytes))
  return (
    <ul className="space-y-1">
      {items.map((it) => (
        <li key={it.key}>
          <button onClick={() => onPick?.(it)} title={`${fmtBytes(it.bytes)} · ${t('{n} flows', { n: fmtNum(it.flows) })}`}
            className="group relative flex w-full cursor-pointer items-center justify-between gap-3 overflow-hidden rounded-lg px-2.5 py-1.5 text-left text-sm hover:bg-[var(--panel-2)]">
            <span className="absolute inset-y-1 left-0 rounded-r bg-[var(--accent,#3987e5)]" style={{ width: `${Math.max(2, (it.bytes / max) * 100)}%`, opacity: 0.16 }} />
            <span className="relative min-w-0 truncate">{label(it)}</span>
            <span className="relative shrink-0 tabular-nums text-muted">{fmtBytes(it.bytes)}</span>
          </button>
        </li>
      ))}
    </ul>
  )
}

function DirIcon({ d }: { d: string }) {
  if (d === 'in') return <ArrowDownLeft className="size-4 text-sky-500" aria-label={t('Download')} />
  if (d === 'out') return <ArrowUpRight className="size-4 text-amber-500" aria-label={t('Upload')} />
  return <ArrowLeftRight className="size-4 text-muted" aria-label={t('Internal')} />
}

export default function Flows() {
  const { user } = useAuth()
  const [st, set] = useUrlState({ preset: '24h', from: '', to: '', site: '', ip: '', port: '', country: '', client: '', direction: '' })
  const range = useMemo(() => toRange(st), [st.preset, st.from, st.to]) // eslint-disable-line react-hooks/exhaustive-deps
  const qs = useMemo(() => {
    const q = new URLSearchParams({ from: range.from.toISOString().replace(/\.\d+Z$/, 'Z'), to: range.to.toISOString().replace(/\.\d+Z$/, 'Z') })
    for (const k of ['site', 'ip', 'port', 'country', 'client', 'direction'] as const) if (st[k]) q.set(k, st[k])
    return q.toString()
  }, [range, st])
  const sum = useAsync(() => api.get<Summary>('/flows/summary?top=10&' + qs), [qs])
  const rows = useAsync(() => api.get<{ rows: FlowRow[] }>('/flows?limit=100&' + qs), [qs])
  const s = sum.data
  const reload = () => { sum.reload(); rows.reload() }

  const ink = chartInk()
  const series = useMemo(() => (s?.series ?? []).map((p) => ({ t: new Date(p.t).getTime(), in: bps(p.in, s!.step), out: bps(p.out, s!.step) })), [s])
  const dl = s?.series.reduce((a, p) => a + p.in, 0) ?? 0
  const ul = s?.series.reduce((a, p) => a + p.out, 0) ?? 0

  const chips: [keyof typeof st, string][] = [
    ['client', t('Client')], ['ip', t('IP address')], ['port', t('Port')], ['country', t('Country')], ['direction', t('Direction')],
  ]
  const active = chips.filter(([k]) => st[k])

  return (
    <>
      <PageHeader title={t('Traffic flows')} subtitle={t('Who talks to whom, how much and over which ports, from NetFlow / IPFIX of your UniFi gateway')} icon={<Waypoints className="size-5" />}
        actions={<>
          <SiteFilter value={st.site} onChange={(site) => set({ site })} />
          <RangePicker value={st} onChange={(r) => set({ preset: r.preset, from: r.from ?? '', to: r.to ?? '' })} />
          <RefreshButton onClick={reload} loading={sum.loading} />
          {user.role === 'admin' && <Link to="/data-sources"><Button icon={<Settings2 className="size-4" />}>{t('Data sources')}</Button></Link>}
        </>} />

      {active.length > 0 && (
        <div className="mb-4 flex flex-wrap items-center gap-2">
          {active.map(([k, label]) => (
            <button key={k} onClick={() => set({ [k]: '' })} className="panel inline-flex cursor-pointer items-center gap-1.5 rounded-full px-3 py-1 text-sm hover:bg-[var(--panel-2)]">
              <span className="text-muted">{label}:</span>
              <span className="font-medium">{k === 'country' ? `${flag(st.country)} ${countryName(st.country)}` : k === 'direction' ? t(st.direction === 'in' ? 'Download' : st.direction === 'out' ? 'Upload' : 'Internal') : st[k]}</span>
              <X className="size-3.5 text-muted" />
            </button>
          ))}
        </div>
      )}

      {sum.error ? <Card><p className="text-sm text-red-500">{sum.error}</p></Card>
        : !s ? <div className="grid place-items-center py-24"><Spinner /></div>
          : s.flows === 0 && active.length === 0 ? (
            <Card>
              <Empty icon={<Waypoints className="size-8" />} title={t('No flows yet')}
                text={t('Turn on NetFlow (IPFIX) in UniFi Network under Settings → CyberSecure → Traffic Logging and send it to this server on UDP port 2055. Then switch on the NetFlow collector under Data sources.')}
                action={<div className="flex gap-2">
                  <Link to="/howto/netflow"><Button>{t('How-to guide')}</Button></Link>
                  {user.role === 'admin' && <Link to="/data-sources"><Button variant="primary">{t('Data sources')}</Button></Link>}
                </div>} />
            </Card>
          ) : (
            <>
              <div className="mb-6 grid grid-cols-2 gap-4 xl:grid-cols-4">
                <Stat label={t('Total traffic')} value={fmtBytes(s.bytes)} sub={t('{n} packets', { n: fmtNum(s.packets) })} accent="#6366f1" icon={<Layers className="size-5" />} />
                <button onClick={() => set({ direction: st.direction === 'in' ? '' : 'in' })} className="cursor-pointer rounded-2xl text-left">
                  <Stat label={t('Download')} value={fmtBytes(dl)} sub={t('From the internet to your network')} accent="#0ea5e9" icon={<Download className="size-5" />} />
                </button>
                <button onClick={() => set({ direction: st.direction === 'out' ? '' : 'out' })} className="cursor-pointer rounded-2xl text-left">
                  <Stat label={t('Upload and internal')} value={fmtBytes(ul)} sub={t('From your network')} accent="#f59e0b" icon={<Upload className="size-5" />} />
                </button>
                <Stat label={t('Flows')} value={fmtNum(s.flows)} sub={t('Connections seen by the gateway')} accent="#10b981" icon={<Waypoints className="size-5" />} />
              </div>

              <Card title={t('Throughput')} subtitle={t('Average per interval')} className="mb-6">
                <div className="h-64">
                  <ResponsiveContainer>
                    <AreaChart data={series} margin={{ left: 8, right: 8, top: 8 }}>
                      <CartesianGrid stroke={ink.grid} vertical={false} />
                      <XAxis dataKey="t" type="number" scale="time" domain={['dataMin', 'dataMax']} stroke={ink.axis} fontSize={11} tickLine={false}
                        tickFormatter={(v: number) => new Date(v).toLocaleString(locale(), s.step >= 3600 ? { day: '2-digit', month: '2-digit', hour: '2-digit', hourCycle: 'h23' } : { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })} />
                      <YAxis stroke={ink.axis} fontSize={11} tickLine={false} axisLine={false} width={80} tickFormatter={(v: number) => fmtRate(v)} />
                      <Tooltip contentStyle={{ background: ink.tip, border: 'none', borderRadius: 12, fontSize: 12 }} labelFormatter={(v) => fmtTime(v as number)}
                        formatter={(v, k) => [fmtRate(v as number), k === 'in' ? t('Download') : t('Upload and internal')]} />
                      <Area type="monotone" dataKey="in" stroke="#0ea5e9" fill="#0ea5e9" fillOpacity={0.18} strokeWidth={2} isAnimationActive={false} />
                      <Area type="monotone" dataKey="out" stroke="#f59e0b" fill="#f59e0b" fillOpacity={0.12} strokeWidth={2} isAnimationActive={false} />
                    </AreaChart>
                  </ResponsiveContainer>
                </div>
              </Card>

              <div className="mb-6 grid grid-cols-1 gap-6 lg:grid-cols-2 2xl:grid-cols-3">
                <Card title={<span className="inline-flex items-center gap-2"><Users className="size-4 text-muted" />{t('Top clients')}</span>}>
                  <ByteList items={s.clients} onPick={(x) => set({ client: x.key })}
                    label={(x) => <><span className="font-medium">{x.label || x.key}</span>{x.label && <span className="ml-2 font-mono text-xs text-muted">{x.key}</span>}</>} />
                </Card>
                <Card title={<span className="inline-flex items-center gap-2"><Globe2 className="size-4 text-muted" />{t('Top destinations')}</span>}>
                  <ByteList items={s.remotes} onPick={(x) => set({ ip: x.key })}
                    label={(x) => <>{x.extra && <span className="mr-1.5">{flag(x.extra)}</span>}<span className="font-mono text-[13px]">{x.key}</span>{x.label && <span className="ml-2 text-xs text-muted">{x.label}</span>}</>} />
                </Card>
                <Card title={<span className="inline-flex items-center gap-2"><Plug className="size-4 text-muted" />{t('Top services')}</span>}>
                  <ByteList items={s.ports} onPick={(x) => set({ port: x.key.split('/')[0] })}
                    label={(x) => <><span className="font-mono text-[13px]">{x.key}</span>{serviceName(x.key) && <span className="ml-2 text-xs text-muted">{serviceName(x.key)}</span>}</>} />
                </Card>
                <Card title={<span className="inline-flex items-center gap-2"><Globe2 className="size-4 text-muted" />{t('Top countries')}</span>}>
                  <ByteList items={s.countries} onPick={(x) => set({ country: x.key })} empty={t('Turn on GeoIP to see countries')}
                    label={(x) => <>{flag(x.key)} {countryName(x.key)}</>} />
                </Card>
                <Card title={<span className="inline-flex items-center gap-2"><Building2 className="size-4 text-muted" />{t('Top networks')}</span>} className="2xl:col-span-2">
                  <ByteList items={s.orgs} empty={t('Turn on GeoIP to see networks')} label={(x) => x.key} />
                </Card>
              </div>

              <Card pad={false} title={t('Latest flows')} subtitle={t('The 100 most recent flows that match the filters')}>
                {!rows.data ? <div className="grid place-items-center py-10"><Spinner /></div> : !rows.data.rows.length ? <p className="p-6 text-center text-sm text-muted">{t('No flows match these filters.')}</p> : (
                  <div className="overflow-x-auto scroll-thin">
                    <table className="w-full text-sm">
                      <thead className="text-left text-[11px] uppercase tracking-wide text-muted"><tr className="border-b border-app">
                        <th className="py-3 pl-5 font-medium">{t('Time')}</th><th className="px-3 py-3 font-medium">{t('Client')}</th><th className="px-1 py-3" />
                        <th className="px-3 py-3 font-medium">{t('Remote')}</th><th className="px-3 py-3 font-medium">{t('Service')}</th>
                        <th className="px-3 py-3 text-right font-medium">{t('Bytes')}</th><th className="px-5 py-3 text-right font-medium">{t('Packets')}</th>
                      </tr></thead>
                      <tbody>
                        {rows.data.rows.map((r, i) => {
                          const svc = `${r.remote_port}/${r.proto}`
                          return (
                            <tr key={i} className="border-b border-app/60 hover:bg-[var(--panel-2)]">
                              <td className="whitespace-nowrap py-2 pl-5 text-muted">{fmtTime(r.ts)}</td>
                              <td className="px-3 py-2">
                                <button className="cursor-pointer text-left hover:underline" onClick={() => set({ client: r.client_ip })}>
                                  <div className="font-medium">{r.client_name || r.client_ip}</div>
                                  {r.client_name && <div className="font-mono text-[11px] text-muted">{r.client_ip}</div>}
                                </button>
                              </td>
                              <td className="px-1 py-2"><DirIcon d={r.direction} /></td>
                              <td className="px-3 py-2">
                                <button className="cursor-pointer text-left hover:underline" onClick={() => set({ ip: r.remote_ip })}>
                                  <div className="font-mono text-[13px]">{r.remote_country && <span className="mr-1">{flag(r.remote_country)}</span>}{r.remote_ip}</div>
                                  {r.remote_org && <div className="text-[11px] text-muted">{r.remote_org}</div>}
                                </button>
                              </td>
                              <td className="whitespace-nowrap px-3 py-2"><span className="font-mono text-xs">{svc}</span>{serviceName(svc) && <Badge className="ml-1.5">{serviceName(svc)}</Badge>}</td>
                              <td className="px-3 py-2 text-right tabular-nums">{fmtBytes(r.bytes)}{r.sampling > 1 && <span className="ml-1 text-[11px] text-muted" title={t('Estimated from 1 in {n} sampled packets', { n: r.sampling })}>~</span>}</td>
                              <td className="px-5 py-2 text-right tabular-nums">{fmtNum(r.packets)}</td>
                            </tr>
                          )
                        })}
                      </tbody>
                    </table>
                  </div>
                )}
              </Card>
            </>
          )}
    </>
  )
}
