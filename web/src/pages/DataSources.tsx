// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { Plug, Save, Waypoints, Cpu, BellRing, RefreshCw, CheckCircle2, AlertCircle, CircleOff, BookOpen } from 'lucide-react'
import { api } from '../api'
import { Badge, Button, Card, CopyBox, Field, Input, PageHeader, Spinner, Toggle, useToast } from '../components/ui'
import { fmtAgo, fmtNum } from '../lib/format'
import { t } from '../i18n'

interface Settings {
  netflow: { enabled: boolean; port: number; retention_days: number }
  device_stats: { enabled: boolean; interval_seconds: number; retention_days: number }
  webhook: { enabled: boolean; token: string }
}
interface Exporter { ip: string; site: string; version: number; last_seen: string; packets: number; flows: number; sampling: number }
interface View extends Settings {
  webhook_url: string
  controllers: number
  webhooks_received: number
  netflow_status?: {
    enabled: boolean; listening: boolean; port: number; error?: string; packets: number; flows: number; inserted: number; errors: number; dropped: number
    rejected: number; insert_errors: number; templates: number; missing_template: number; rejected_templates: number; allowlist: boolean; last_error?: string; exporters: Exporter[]
  }
  device_stats_status?: { enabled: boolean; last_run: string; devices: number; inserted: number; errors: Record<string, string> }
}

const zero = (s?: string) => !s || s.startsWith('0001-')

function State({ ok, warn, label }: { ok: boolean; warn?: boolean; label: string }) {
  return (
    <span className="inline-flex items-center gap-1.5 text-sm">
      {ok ? <CheckCircle2 className="size-4 text-emerald-500" /> : warn ? <AlertCircle className="size-4 text-amber-500" /> : <CircleOff className="size-4 text-muted" />}
      {label}
    </span>
  )
}

function Num({ label, value, bad }: { label: string; value: number; bad?: boolean }) {
  return (
    <div className="rounded-xl bg-[var(--panel-2)] px-3 py-2">
      <div className="text-[11px] uppercase tracking-wide text-muted">{label}</div>
      <div className={'text-lg font-semibold tabular-nums ' + (bad && value ? 'text-amber-500' : '')}>{fmtNum(value)}</div>
    </div>
  )
}

export default function DataSources() {
  const toast = useToast()
  const [v, setV] = useState<View>()
  const [busy, setBusy] = useState(false)
  const load = () => api.get<View>('/settings/data-sources').then(setV).catch((e) => toast('err', e.message))
  useEffect(() => { load(); const id = setInterval(() => api.get<View>('/settings/data-sources').then((n) => setV((o) => o && { ...o, netflow_status: n.netflow_status, device_stats_status: n.device_stats_status, webhooks_received: n.webhooks_received })), 5000); return () => clearInterval(id) }, []) // eslint-disable-line react-hooks/exhaustive-deps
  if (!v) return <div className="grid place-items-center py-24"><Spinner /></div>
  const up = <K extends keyof Settings>(k: K, p: Partial<Settings[K]>) => setV({ ...v, [k]: { ...v[k], ...p } })
  const save = async () => {
    setBusy(true)
    try {
      setV(await api.put<View>('/settings/data-sources', { netflow: v.netflow, device_stats: v.device_stats, webhook: v.webhook }))
      toast('ok', t('Saved'))
    } catch (e) { toast('err', (e as Error).message) } finally { setBusy(false) }
  }
  const rotate = async () => {
    try { setV(await api.post<View>('/settings/data-sources/webhook/rotate')); toast('ok', t('New webhook address created; update it in UniFi')) } catch (e) { toast('err', (e as Error).message) }
  }
  const nf = v.netflow_status
  const ds = v.device_stats_status
  const host = window.location.hostname

  return (
    <>
      <PageHeader title={t('UniFi data sources')} subtitle={t('Receive more from UniFi than syslog: traffic flows, device health and Alarm Manager alarms')} icon={<Plug className="size-5" />}
        actions={<Button variant="primary" loading={busy} onClick={save} icon={<Save className="size-4" />}>{t('Save')}</Button>} />

      <div className="grid grid-cols-1 gap-6 xl:grid-cols-3">
        <Card className="xl:col-span-2" title={<span className="inline-flex items-center gap-2"><Waypoints className="size-4 text-muted" />{t('NetFlow / IPFIX collector')}</span>}
          subtitle={t('Traffic flows from the gateway: allowed and blocked connections, bytes and packets per client')}
          actions={<Link to="/howto/netflow"><Button icon={<BookOpen className="size-4" />}>{t('How-to guide')}</Button></Link>}>
          <div className="space-y-5">
            <Toggle checked={v.netflow.enabled} onChange={(enabled) => up('netflow', { enabled })} label={t('Receive NetFlow / IPFIX')}
              description={t('Listens on UDP. Supports NetFlow v5, v9 and IPFIX (v10), with templates and sampling.')} />
            <div className="grid gap-4 md:grid-cols-2">
              <Field label={t('UDP port')} hint={t('UniFi uses 2055 by default')}>
                <Input type="number" min={1} max={65535} value={v.netflow.port} onChange={(e) => up('netflow', { port: Number(e.target.value) })} />
              </Field>
              <Field label={t('Keep flows for (days)')} hint={t('Flows are many small rows; 30 days is a good start')}>
                <Input type="number" min={1} max={3650} value={v.netflow.retention_days} onChange={(e) => up('netflow', { retention_days: Number(e.target.value) })} />
              </Field>
            </div>
            <div className="rounded-xl bg-[var(--panel-2)] p-4 text-sm">
              <div className="mb-1 font-medium">{t('In UniFi Network')}</div>
              <p className="text-muted">{t('Settings → CyberSecure → Traffic Logging → NetFlow (IPFIX): turn it on, server {host}, port {port}, version IPFIX (10).', { host, port: v.netflow.port })}</p>
            </div>
            {nf && (
              <div className="space-y-3 border-t border-app pt-4">
                <div className="flex flex-wrap items-center gap-4">
                  <State ok={nf.listening} warn={nf.enabled && !nf.listening} label={nf.listening ? t('Listening on UDP {port}', { port: nf.port }) : nf.enabled ? t('Not listening') : t('Off')} />
                  {nf.error && <span className="text-xs text-red-500">{nf.error}</span>}
                </div>
                <div className="grid grid-cols-2 gap-2 md:grid-cols-4">
                  <Num label={t('Packets')} value={nf.packets} />
                  <Num label={t('Flows')} value={nf.flows} />
                  <Num label={t('Stored')} value={nf.inserted} />
                  <Num label={t('Templates')} value={nf.templates} />
                  <Num label={t('Decode errors')} value={nf.errors} bad />
                  <Num label={t('Waiting for template')} value={nf.missing_template} bad />
                  <Num label={t('Dropped (queue full)')} value={nf.dropped} bad />
                  <Num label={t('Rejected (allowlist)')} value={nf.rejected} bad />
                </div>
                {nf.rejected_templates > 0 && <Num label={t('Templates refused (table full)')} value={nf.rejected_templates} bad />}
                {nf.enabled && !nf.allowlist && (
                  <p className="flex items-start gap-2 rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 text-sm text-amber-600 dark:text-amber-400">
                    <AlertCircle className="mt-0.5 size-4 shrink-0" />
                    <span>{t('Anyone who can reach this UDP port can send flows. Turn on the source allowlist so only your UniFi gateways are accepted.')} <Link to="/allowlist" className="underline">{t('Source allowlist')}</Link></span>
                  </p>
                )}
                {nf.last_error && <p className="text-xs text-red-500">{nf.last_error}</p>}
                {nf.exporters.length > 0 && (
                  <table className="w-full text-sm">
                    <thead className="text-left text-[11px] uppercase tracking-wide text-muted"><tr className="border-b border-app">
                      <th className="py-2 font-medium">{t('Exporter')}</th><th className="py-2 font-medium">{t('Site')}</th><th className="py-2 font-medium">{t('Version')}</th>
                      <th className="py-2 font-medium">{t('Sampling')}</th><th className="py-2 text-right font-medium">{t('Flows')}</th><th className="py-2 text-right font-medium">{t('Last seen')}</th>
                    </tr></thead>
                    <tbody>
                      {nf.exporters.map((e) => (
                        <tr key={e.ip} className="border-b border-app/60">
                          <td className="py-2 font-mono text-xs">{e.ip}</td>
                          <td className="py-2">{e.site === 'default' ? t('Default') : e.site}</td>
                          <td className="py-2">{e.version === 10 ? 'IPFIX' : e.version ? `NetFlow v${e.version}` : '–'}</td>
                          <td className="py-2">{e.sampling > 1 ? `1:${e.sampling}` : t('None')}</td>
                          <td className="py-2 text-right tabular-nums">{fmtNum(e.flows)}</td>
                          <td className="py-2 text-right text-muted">{fmtAgo(e.last_seen)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
                <Link to="/flows" className="inline-flex text-sm text-indigo-500 hover:underline">{t('Open traffic flows')} →</Link>
              </div>
            )}
          </div>
        </Card>

        <div className="space-y-6">
          <Card title={<span className="inline-flex items-center gap-2"><Cpu className="size-4 text-muted" />{t('Device statistics')}</span>}
            subtitle={t('CPU, memory, load, uptime and uplink throughput of every UniFi device, from the UniFi Network API')}>
            <div className="space-y-4">
              <Toggle checked={v.device_stats.enabled} onChange={(enabled) => up('device_stats', { enabled })} label={t('Collect device statistics')} />
              <div className="grid grid-cols-2 gap-3">
                <Field label={t('Every (seconds)')}><Input type="number" min={30} max={3600} value={v.device_stats.interval_seconds} onChange={(e) => up('device_stats', { interval_seconds: Number(e.target.value) })} /></Field>
                <Field label={t('Keep (days)')}><Input type="number" min={1} max={3650} value={v.device_stats.retention_days} onChange={(e) => up('device_stats', { retention_days: Number(e.target.value) })} /></Field>
              </div>
              {v.controllers === 0 ? (
                <p className="text-sm text-amber-500">{t('Add a UniFi controller with an API key first.')} <Link to="/controllers" className="underline">{t('UniFi controllers')}</Link></p>
              ) : ds && (
                <div className="space-y-2 text-sm">
                  <State ok={ds.enabled && !zero(ds.last_run) && !Object.keys(ds.errors).length} warn={ds.enabled && Object.keys(ds.errors).length > 0}
                    label={!ds.enabled ? t('Off') : zero(ds.last_run) ? t('Waiting for the first poll') : t('{n} devices, {ago}', { n: ds.devices, ago: fmtAgo(ds.last_run) })} />
                  {Object.entries(ds.errors).map(([c, e]) => <p key={c} className="text-xs text-red-500">{c}: {e}</p>)}
                  {ds.enabled && <Link to="/devices" className="flex w-fit text-indigo-500 hover:underline">{t('See them on Devices')} →</Link>}
                </div>
              )}
            </div>
          </Card>

          <Card title={<span className="inline-flex items-center gap-2"><BellRing className="size-4 text-muted" />{t('Alarm Manager webhook')}</span>}
            subtitle={t('UniFi Alarm Manager (Network, Protect and Access) calls this address when an alarm fires')}
            actions={<Link to="/howto/alarm-manager"><Button icon={<BookOpen className="size-4" />} title={t('How-to guide')} /></Link>}>
            <div className="space-y-4">
              <Toggle checked={v.webhook.enabled} onChange={(enabled) => up('webhook', { enabled })} label={t('Accept Alarm Manager webhooks')}
                description={t('Alarms become log lines in their category, so you can search, forward and alert on them.')} />
              {v.webhook.enabled && v.webhook_url ? (
                <>
                  <Field label={t('Webhook URL (POST or GET)')} hint={t('Keep it secret: the long code in the address is the password.')}>
                    <CopyBox text={v.webhook_url} />
                  </Field>
                  <div className="flex items-center justify-between text-sm">
                    <Badge>{t('{n} received', { n: fmtNum(v.webhooks_received) })}</Badge>
                    <Button onClick={rotate} icon={<RefreshCw className="size-4" />}>{t('New address')}</Button>
                  </div>
                </>
              ) : v.webhook.enabled && <p className="text-sm text-muted">{t('Save to create the webhook address.')}</p>}
            </div>
          </Card>
        </div>
      </div>
    </>
  )
}
