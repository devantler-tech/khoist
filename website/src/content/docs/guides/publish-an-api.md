---
title: Publish an API
description: Register the metadata of an independently operated HTTPS API.
---

Use this guide when your team already operates an API. KHoist will describe that
API; the service keeps its data, authentication, deployment and lifecycle.

## Prepare the description

Download the [example declaration](/examples/harbour-product.yaml). Replace its
`example.com` identities and URLs with values your team controls, and set the
owner and contract version. Keep `metadata.namespace: products` for the commands
below. If you choose another namespace, replace `products` in every command as
well as in the declaration. The example URLs are placeholders. The first line of the
file lets [your editor suggest fields and mark mistakes](/guides/check-declarations/#get-help-while-you-write).

```yaml
outputs:
  - name: observations
    protocol: OpenAPI
    url: https://api.example.com/observations
    contractUrl: https://api.example.com/openapi.json
    mediaType: application/json
```

Give each output a stable name. Clients select that name, so changing it changes
the product contract. Output and contract links must use HTTPS.
Never include passwords, access tokens, connection strings or records in the resource.

## Validate before applying

Save your edited declaration as `product.yaml`. You can use the released checker for
[Linux](/guides/check-declarations/#check-files-on-linux-without-go),
[Apple Silicon](/guides/check-declarations/#check-files-on-a-mac-without-go), or
[Windows x64](/guides/check-declarations/#check-files-on-windows-without-go).
Follow the download and checksum steps for your system, then point the example command's
`--file` argument at your saved `product.yaml`.

From a source checkout, you can also run the checker with Go:

```bash
PUBLISHER_PREFLIGHT_ENABLED=true go run ./cmd/product-check --file product.yaml
```

Correct any errors. A pass validates public declarations, not endpoint access.
See [check declarations](/guides/check-declarations/) for reports and exit codes.

## Publish to Kubernetes

Select the cluster where you installed the controller. If the `products` namespace
does not exist, run `kubectl create namespace products`. The installation example
leaves this namespace in place.

Apply the file and inspect the product. Use your product name in the lookup.

```bash
kubectl apply -f product.yaml
kubectl --namespace products get dataproduct harbour-observations -o yaml
```

Check `status.conditions` and the registry entry.

Without an independent connector or contract observer, readiness is a metadata
observation. It does not mean KHoist queried the service successfully.
Use the [readiness troubleshooting guide](/troubleshooting/) to interpret conditions.

If your team needs to share public metadata with a dataspace provider, see how to
[export an offline catalog](/guides/export-a-catalog/) from a local catalog snapshot.

## Update or withdraw

Update the declaration through your normal reviewed deployment workflow.
Version the product contract deliberately when changing output semantics.
To withdraw this example's metadata:

```bash
kubectl --namespace products delete dataproduct harbour-observations
```

This does not delete the independently operated API or its data.
