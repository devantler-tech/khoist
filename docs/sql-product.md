# Publish a PostgreSQL table

The optional `sql-product` workload serves one PostgreSQL table as a read-only HTTPS API. Use it as
the query side of a product whose database runs in the same namespace, for example under
[CloudNativePG](engine-providers.md). It is absent from default chart installations.

The controller never receives the database credentials or the data.

## The contract

| Path                | Answer                                                               |
|---------------------|----------------------------------------------------------------------|
| `GET /api/rows`     | `{"rows":[{"id":"…","value":"…"}]}`, ordered by `id`                 |
| `GET /openapi.json` | The OpenAPI 3.1 description of that response                         |
| `GET /healthz`      | 200 while the process runs, whether or not the database is reachable |

The workload reads this fixed table, and callers cannot change the query:

```sql
CREATE TABLE public.catalog_rows (id text PRIMARY KEY, value text NOT NULL);
```

A response holds at most 100 rows, with 128 characters in `id` and 1,024 in `value`. A table beyond
those limits gives `503`, never a shortened answer. To publish another table, create a view with this
name and these columns.

Every failed read gives callers the same `503` text. Query parameters give `400`, and any method other
than GET gives `405`. Check the workload log for a fixed reason. It includes a code for
recognized PostgreSQL failures and omits the server message. An unknown code gives
`PostgreSQL rejected the read`.

| Reason or code                        | What to check                                                                          |
|---------------------------------------|----------------------------------------------------------------------------------------|
| Credentials or CA unavailable         | Check that each mounted path resolves to a readable, regular file.                     |
| Connection failed, `57P01` or `57P03` | Check the database, network and certificate. Wait for startup to finish.               |
| `28P01` or `28000`                    | Check the reader role and rotate the mounted password to match it.                     |
| `42501`                               | Restore read access to the schema and table.                                           |
| `3D000`, `42P01`, `42703` or `42883`  | Check the database name, table, column names and text types.                           |
| `53100` or `53300`                    | Restore free disk space or connection capacity.                                        |
| Timeout or `57014`                    | Check locks and query duration. PostgreSQL can cancel a statement after four seconds.  |
| `25006`                               | Check whether a view requires writes. A read-only database can serve the fixed SELECT. |

Each request has five seconds, including the wait for one of four read slots.
The next request reads the files again and starts a fresh connection. There is no
application retry loop. A healthy `/healthz` does not prove that the table can be read.

## What you provide

- **A read-only database role** with `SELECT` on the table and no other rights. The workload also
  opens read-only sessions, but the role's own rights are the protection.
- **Three Secrets in the release namespace:** the role's `username` and `password`; the `ca.crt` that
  signed the database's certificate; and a `tls.crt` and `tls.key` for the API. The certificate must
  name the Service, `<release>-sql-product.<namespace>.svc.cluster.local`.
- **A network plugin that enforces NetworkPolicy.** Only pods with the consumer labels in
  the release namespace can reach the API, and the workload can reach only the database pods and DNS.

With CloudNativePG, `<cluster>-app` holds the user name and password, and `<cluster>-ca` holds the CA.
The application user owns its database by default, so reduce its rights as the
[acceptance test](real-postgresql-acceptance.md) does.

## Switch it on

```yaml
sqlProduct:
  enabled: true
  databaseHost: warehouse-rw.products.svc.cluster.local
  databaseName: catalog
  databasePodLabels:
    cnpg.io/cluster: warehouse
  credentialsSecretName: warehouse-app
  databaseCASecretName: warehouse-ca
  tlsSecretName: warehouse-api-tls
  consumerPodLabels:
    app: trusted-consumer
```

Then register the API with a `DataProduct`. The [SQL example](examples/sql-provider-product.yaml) shows
one: set `url` to `https://<release>-sql-product.<namespace>.svc.cluster.local/api/rows` and
`contractUrl` to the same host's `/openapi.json`.

A changed password or a renewed certificate takes effect when Kubernetes updates the mounted files,
without a restart. To stop publishing, set `sqlProduct.enabled=false`; the database is not touched.

## Check recovery locally

Run as a non-root user with `initdb`, `pg_ctl`, PostgreSQL and OpenSSL on your path.
Keep port 5432 free on loopback.

```bash
KHOIST_TEST_POSTGRES=1 go test -count=1 -run TestLocalPostgresRecovery ./internal/sqlproduct
```

The test starts a temporary database with fictional records and a local TLS certificate.
It exercises credential rotation, permission changes, lock waits, schema changes and a restart.
The server raises the disk-full code without filling your disk.
