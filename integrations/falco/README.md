# Quilzo's audit log in Falco

A Falco plugin that receives Quilzo's audit log as Quilzo writes it, checks
each batch before Falco sees a record of it, and gives Falco rules the
record's fields: what was done, by whom (a person, a program or an AI
agent), on what, and with what outcome.

Quilzo pushes its audit log to the address in its setting
`siem.stream.url`: batches of OCSF records, each following the last, each
signed over HTTP (RFC 9421) with the stream's key and carrying a tree head
signed with the log's head keys. The plugin is that address. It takes a
batch only when the signature verifies, the batch follows the last one it
holds, and the records rebuild the signed tree head. The checks are
Quilzo's own receiver (`internal/auditstream`), not a copy of it.

What only this source can tell a rule: a batch that Quilzo's own key signed
and that does not prove what it carries is an event of its own, because the
log on the Quilzo side was changed after it was written, or forked from the
one the plugin holds. The rule *Quilzo audit log changed or forked* in
`rules/quilzo_rules.yaml` raises it.

## Build

The plugin is a module of its own, because it needs Falco's plugin SDK and
cgo and Quilzo itself needs neither.

```bash
cd integrations/falco
go test ./...
CGO_ENABLED=1 go build -buildmode=c-shared -o libquilzo.so ./libquilzo
```

## Set it up

On the Quilzo side, print what the plugin checks batches against:

```bash
quilzo siem stream key --json > quilzo-keys.json
```

In `falco.yaml`, with the plugin as the only source (`nodriver`), or beside
the system-call source:

```yaml
engine:
  kind: nodriver
load_plugins: [quilzo]
plugins:
  - name: quilzo
    library_path: /usr/share/falco/plugins/libquilzo.so
    init_config:
      keys: /etc/falco/quilzo-keys.json
      state: /var/lib/falco/quilzo
    open_params: "http://0.0.0.0:9655/quilzo"
rules_files:
  - /etc/falco/quilzo_rules.yaml
```

Then point Quilzo at it; `quilzo serve` sends what is waiting every round
from then on, and `quilzo siem stream send` sends it now:

```bash
quilzo config set siem.stream.url http://falco.internal:9655/quilzo
quilzo siem stream status
```

An address outside this machine's network also needs
`siem.stream.allow_remote`, with a reason.

`init_config` takes:

- `keys` (required): the file `quilzo siem stream key --json` printed.
- `state` (required): a directory the plugin keeps what it holds in, so a
  restart neither loses its place nor hands the log's history to the rules
  again.
- `replay`: hand on the records written before the plugin first started.
  Off, they are checked and held, and the rules see what is written from
  then on, including while Falco was stopped.
- `origin`: the address Quilzo was given, `https://host:port`, when a proxy
  in front of the plugin ends TLS. The sender signs the address it sent to,
  and behind a proxy the request names another.
- `tls_cert` and `tls_key`: serve an `https://` `open_params` address.
- `max_batch_bytes`: the largest request taken; 32 MiB unless set.

`falco --list=quilzo` lists the fields rules read, with what each holds.

## What it does not do

- **Names.** Who acted is the pseudonym Quilzo's log keeps, unless the
  stream is set to reveal identifiers (`siem.stream.reveal`). The rules
  match on what was done, never on a person.
- **Registry ID.** The plugin uses event source ID 999, which Falco's plugin
  registry keeps for plugins in development. Other plugins in development
  may use the same ID. Quilzo has no ID of its own in the registry yet.
- **Delivery past Falco.** A batch is answered as held once its records are
  handed to Falco, not once a rule has read them: a Falco that stops with
  records in its queue does not read them, and they are not sent again.
- **Floods.** A request nobody signed is reported at most once a minute,
  with how many it stands for, so whoever can reach the address cannot fill
  Falco's output.
