# Extra UniFi data sources

Syslog only shows part of what a UniFi network knows. Under **Settings → UniFi data sources** (admin only) the server can receive three more kinds of data. All three are off until you switch them on.

## Traffic flows (NetFlow / IPFIX)

UniFi gateways can export a record of every connection, allowed or blocked, with bytes and packets. Syslog firewall logs only cover blocked traffic and rules you log explicitly, so flows are the only way to see who talks to whom and how much.

**In UniFi Network** (Network 9.1 or later, UniFi OS 4.2.8 or later, the console needs storage): *Settings → CyberSecure → Traffic Logging → NetFlow (IPFIX)*. Turn it on, enter the IP address of this server, port **2055** and version **IPFIX (10)**.

**In the server**: turn on *Receive NetFlow / IPFIX*. The collector listens on UDP 2055 (configurable, never 514) and understands NetFlow v5, v9 and IPFIX with templates, options templates, variable-length fields and sampling. Sampled byte and packet counts are scaled up by the sampling rate.

Each flow is enriched like a log line: site (from the exporter IP), direction (in, out, internal or external), client name from the UniFi controller or DHCP, and country and provider of the remote address. Flows go to their own ClickHouse table `flows` with their own retention (30 days by default), apart from the logs.

The **Traffic flows** page shows total traffic, throughput over time, and the top clients, destinations, services, countries and networks. Click any entry to filter on it.

**Security**: anyone who can reach the UDP port can send flows and templates. Turn on the [source allowlist](../README.md#users-roles-and-security) so only your gateways are accepted; the data sources page warns while it is off. The decoder limits templates (256 per exporter, 4096 in total, new ones are refused once full) and rows per packet (1024).

## Device statistics (UniFi Network API)

With a UniFi controller and API key configured (*UniFi controllers*), the server polls `statistics/latest` of every online device through the official Network integration API: CPU, memory, load, uptime, uplink throughput and Wi-Fi retries per radio. The default interval is 60 seconds and samples are kept 90 days in the `device_stats` table.

The **Devices** page gets a *Health* column; click it for 24-hour charts. The Prometheus endpoint exports `uss_unifi_device_cpu_percent`, `_memory_percent`, `_uptime_seconds`, `_uplink_tx_bps` and `_uplink_rx_bps`. With high availability only the active node polls.

## Alarm Manager webhook

UniFi Alarm Manager (Network, Protect and Access) can call a webhook when an alarm fires. Turn on *Accept Alarm Manager webhooks* to get a secret URL:

```
https://<server>/api/webhooks/unifi/<token>
```

In UniFi, add an action *Webhook* with that URL (POST or GET, no headers). Every call becomes a log line with app `unifi-alarm-manager` in the matching category (Protect, Access, WAN, Power, device), with the fields `alarm`, `triggers`, `devices`, `event_id` and `link`. Snapshots (`data:` URIs) are dropped. Alarms can be searched, forwarded and used in alert rules like any other log line.

The token is the only secret: keep the URL private, and use *New address* to rotate it. Plain syslog that uses the same app name is not treated as an alarm.

## New syslog content (Network 10 and 11)

These need no setting:

- **Network 10/11 SIEM (CEF) firewall events** carry the client in `UNIFIsrcClient*` fields; they now fill source IP, client MAC and name, and add `direction`, `src_zone`, `dst_zone`, `dst_domain`, `dst_region`, `risk`, `policy_type`, `bytes` and `packets`.
- **WAN / Internet** (outage, failover, latency, packet loss) and **Power / PoE** (PoE overload, power supply, redundancy) events get their own categories `wan` and `power` instead of `system`.

## Backups

Flows and device statistics are measurements, not logs, and are not included in backups. The settings for all three sources are.
