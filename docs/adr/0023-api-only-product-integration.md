# 0023: API-only product integration

Date: 2026-10-14

Status: Accepted

## Context

Products publish named output endpoints and standard contracts. Their consumers
include other products and independently built applications. A product UI
entrypoint and presentation messaging protocol create another integration
surface without defining data access or helping consumers compose APIs.

The maintainer has chosen API-only data-product integration. Applications own
their interfaces, including accessibility, navigation, appearance and the way
results from several products are combined.

## Decision

Standard published APIs are the product integration contract. Named input/output
references, declared compatibility, ownership and readiness remain public
control-plane metadata. OpenAPI, GraphQL, AsyncAPI and other supported standard
contracts describe their own protocols outside the CRD.

The registry is an API catalog workspace. It displays public metadata and
explicit API/contract links. Selecting a product does not fetch its data or
contract, mount its UI, run publisher code or establish a presentation session.
Its Content Security Policy denies frames and allows connections only to its
own origin. System, Light and Dark are local workspace choices.

Consumer applications select a published output and use their own authorised
transport. Any client library is optional and independent of rendering; APIs
must remain usable without it. A library may help with supported contracts,
bounded reads, cancellation and safe errors. It must not dynamically load
publisher JavaScript or become a general server-driven UI runtime.

Product data, credentials, queries and authenticated proxies stay outside the
controller. A catalog listing, compatible declaration or readiness observation
does not grant data access. Direct browser requests require an intentional
access and cross-origin policy; privileged proxying belongs to the consuming
application or a separate data-plane service.

## Compatibility boundary

Historical descriptors and publisher reports accept bounded legacy UI metadata
using the literal public HTTPS and closed declaration profile. The served
`v1alpha1` contract follows [ADR 0024](0024-retire-legacy-ui-declaration-within-v1alpha1.md).

The KSail release browser consumes its fixed public API directly. The signed
application image ships the independent `publisher-review` executable. Its
report handler honors the publisher-preflight gate and serves inert assets.
[Platform uses the standalone publisher](https://github.com/devantler-tech/platform/issues/4890#issuecomment-7445254804).

Disposable acceptance installs the actual signed UI-free v5.0.0 release and
restores both its running workloads and its product declarations from stored
Helm revisions. Production adoption and its rollback plan remain separate gates;
the installed test alone does not authorize rejecting legacy declarations.

## Consequences

- Consumers can combine APIs and render consistent application interfaces without
  adopting a publisher's UI or coordinating presentation grants.
- The registry preserves discovery, public health, descriptor export, input
  navigation and bounded dependency traces. It observes no product records.
- Specialised interactions belong to consumer applications and need their own
  domain-specific design; a machine-readable API does not provide that UX.
- The registry has no product UI fallback. Applications use named API outputs and
  their own transport and rendering; retired presentation settings cannot restore a session.
- Source validation, publication, installed rollout and independent consumer use
  remain distinct evidence. Normal signed immutable GitOps rollback is the
  production recovery path.
