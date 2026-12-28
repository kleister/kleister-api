# kleister-api chart

Helm chart of the server. Two profiles, set with `profile`:

- `standalone` (default): one replica, SQLite, local uploads and the embedded
  queue on one volume (`persistence`).
- `ha`: several replicas, a networked database, an external queue and an object
  store. See `ci/ha-values.yaml` for a complete example.

The chart refuses combinations the server would refuse (`helm template` fails
with one message per problem).

## Templates

The three charts of the platform share one layout, only the names differ:

| File                                                                                             | Purpose                                                                        |
| ------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------ |
| `_helpers.tpl`                                                                                   | names, labels, profile checks (`validate`), migrate hook helpers               |
| `_config.tpl`                                                                                    | rendering of the config file, the secrets catalogue, the checksums, the mounts |
| `_project.tpl`                                                                                   | what differs per project: hot keys, extra secret groups, computed settings     |
| `server-configmap.yaml`                                                                          | `server.yaml` and `auth.yaml`                                                  |
| `secrets.yaml`                                                                                   | one Secret per group of `secrets` that is needed, from the catalogue           |
| `server-deployment.yaml`, `server-service.yaml`, `server-servicemonitor.yaml`, `server-pdb.yaml` | the server (the pod disruption budget only for `ha`)                           |
| `migrate-job.yaml`, `migrate-secret.yaml`                                                        | the migrate hook, see below                                                    |
| `pvc.yaml`, `serviceaccount.yaml`, `httproute.yaml`                                              | volume, service account, Gateway API route                                     |

There is no cleanup job: the cleanup runs inside the server, in its built-in
worker.

## Configuration

`config` in the values holds the keys of `config/config.yml`, with the same
names, and nothing else (a test fails for a key that is not a configuration
key). The chart renders them into a ConfigMap (`server.yaml`, plus `auth.yaml`
when `authFile` is set) that is mounted as a **directory** at `/etc/kleister`,
never with `subPath`, so the kubelet updates the files in place when the
ConfigMap changes. Every pod gets `--config-file /etc/kleister/server.yaml` as
an argument. **No environment variable carries configuration**, the migrate hook
job below is the only exception.

- Computed by the chart, not set in `config`: `server.addr`, `server.replicas`,
  `metrics.addr`, `log.pretty`, `log.color` and `auth.config`.
- Keys that are not set keep the default of the binary.

### Secrets

Secret values are never part of the file or of `config`. They live under
`secrets.<name>` in the values: a value (the chart makes a Secret of it, values
that are left empty are generated and kept on upgrades where the application
needs one) or `existingSecret` with the key names. Every Secret is mounted
read-only below `/etc/secrets/<name>/` and the file refers to the keys with
`file:///etc/secrets/<name>/<key>`; the server resolves `file://` and
`base64://` for all secret settings when it loads the configuration. A key name
that is set to an empty string is not referenced (for an existing Secret that
does not hold it). Credentials of `config.auth.providers` and
`authFile.providers` use the same references: set
`secrets.providers.existingSecret`, its keys appear below
`/etc/secrets/providers/` and a provider says
`client_secret: file:///etc/secrets/providers/<key>`. `config.auth.providers`
and `config.auth.dex.connectors` are inline; `authFile` (keys `providers` and
`connectors`) becomes `auth.yaml` and `auth.config` points at it, its entries
are appended and names must be unique across both.

### Migrate hook job

For a networked database a `pre-install,pre-upgrade` hook job runs
`database migrate`. On a first install the ConfigMap, the Secrets and the
ServiceAccount of the release do not exist when the hook runs, so the job mounts
nothing of the release and has its own settings in **environment variables**
built from the values (`config.database.*`, `config.authz.*`). The passwords
come from the Secret you keep (`secrets.database.existingSecret`,
`secrets.authz.existingSecret`) or, when the chart makes the Secrets, from the
Secret `<release>-migrate` that is a hook resource itself (weight below the job,
created right before it). Trade-off: the passwords are stored twice, and that
hook Secret stays until the next install or upgrade replaces it, because Helm
does not delete a hook that is not listed. Keep the Secrets yourself to avoid
both. `mise run chart:valid` fails when a hook references an object that is a
regular part of the release.

### Hot or restart

Every key is either **hot** (the process applies a change without a restart) or
**restart**. The pod annotation `checksum/restart` is the checksum of the
rendered file without the hot keys plus the providers, so a change of only hot
keys updates the ConfigMap and leaves the pods alone, everything else rolls
them. The hot keys are listed in the `kleister-api.project.hot` helper of
`templates/_project.tpl`; they are exactly `HotKeys` in `pkg/config/classify.go`
and a test keeps both lists equal (see `SPEC.md` §7.1 for the table).

The process watches the mounted file, reloads it, validates it and applies a
change of hot keys. A file that is invalid or changes a restart key is dropped,
logged with the key names and counted in `kleister_api_config_reloads_total`;
the checksum has rolled the pods for such a change anyway. A rotated Secret
rolls the pods too when its value comes from `values.secrets` or its Secret is a
different one (both are part of the checksum); generated values never change
once the Secret exists, and a rotated existing Secret is not seen by the chart.
Restart keys are read once.

## Schemas

- `values.schema.json` is generated from the comments and values of
  `values.yaml` (`# -- (type) description`, see `hack/chart/schema.py`) and
  makes Helm refuse an unknown key, a wrong type or a value outside an enum.
- `config/config.schema.json` is generated from the config types and describes
  the file that the chart renders.

Regenerate both after changing a key: `mise run schema` (or `task generate`).
`mise run schema:check` (`task schema:check`) fails when they are stale.

## Checks

```bash
mise run chart:lint chart:valid   # or: task chart:lint chart:valid
```

Both run for every profile in `ci/*-values.yaml`: `standalone`, `ha` with
Secrets the user keeps and `ha-created` where the chart makes them. They lint,
render, validate with kubeconform, check the hook references and prove that bad
values (a typo, a wrong type, an unknown profile or enum) are refused.
