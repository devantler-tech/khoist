# Independent EDC import and reference transfer

This test uses Eclipse EDC Connector **1.0.0**, source
`acd13ac728412b89f34f823893f151f7cb7b124d`, to import an unchanged DSP export.
The `json-lib`, `json-ld-lib` and `transform-lib` classes now ship in `core-lib`.
The shared catalog transformers moved from `dsp-catalog-transform-lib` to `dsp-lib`.
The versioned catalog and ODRL transformers still ship in `dsp-catalog-transform-2025`
and `control-plane-transform`.
The importer runs real Titanium JSON-LD expansion and the DSP 2025 catalog and ODRL
transformers. It does not boot a Connector or implement IAM, negotiation or transfer.
EDC uses Jackson 3.3.1. The oracle and OpenAPI libraries still use Jackson 2.21.7.
The POM pins both versions and OpenTelemetry 1.68.0.
EDC 1.0.0 removed the policy extension getter. Both old extension maps were empty.
The importer still rejects extra policy fields before transformation.

The independently authored `expected.json` compares catalog, participant,
dataset, offer and assigner identities; metadata; every supported rule category;
string operands including `007` and `true`; formats; services and endpoint links.
It also compares expanded distribution IDs independently of the typed model.
Two Harbour outputs intentionally share format and service while retaining
different IDs. The projection keeps their multiplicity.

EDC's typed `Distribution` model has no identity member. The observed receipt
therefore says `compatibility: incompatible` and names `typed-distribution-id`.
A successful test confirms this measured limitation; it is **not** a full
interoperability approval. Changing an output ID or collapsing equal signatures
must fail the oracle. Neither #389 nor #126 is satisfied by this checkpoint alone.

## Reference transfer

[ADR 0026](../../../docs/adr/0026-dsp-negotiation-proof-profile.md) selects the
one-output Buoy dataset. Harbour stays in the catalog. Its two outputs cannot
be told apart in the typed model.

Two JVMs run in separate containers on one internal Docker network. Each has
its own EDC stores, processors and HTTPS listener. The consumer has no mount
for the export or the reference file. It knows their expected digests.
The only bootstrap input is disposable trust and client material sent from
provider tmpfs to consumer stdin. OAuth client credentials and the file pull
use separate HTTPS endpoints.

`DspHttp.java` installs the released EDC DSP 2025-1 controllers, dispatchers
and transformers on Jersey. The fixture drives the local EDC processors one
step at a time. Each arrow below is an HTTPS request to the other container.
The two acknowledgments also carry process IDs.

| Sender   | Message                            | Receiver                              |
|----------|------------------------------------|---------------------------------------|
| Consumer | Catalog request                    | Provider returns the export           |
| Consumer | Contract request                   | Provider acknowledges the negotiation |
| Provider | Agreement                          | Consumer                              |
| Consumer | Verification                       | Provider                              |
| Provider | Finalization                       | Consumer                              |
| Consumer | Transfer request                   | Provider acknowledges the transfer    |
| Provider | Start with the file address        | Consumer                              |
| Consumer | Completion after checking the file | Provider                              |

EDC drops all three distribution IDs when it serializes the imported catalog.
It omits the inline service URLs, adds an EDC context and shortens three ODRL
IRIs. The top-level service stays intact. The adapter returns the original
bytes after the EDC catalog endpoint accepts the request and produces a
successful response. The consumer checks the bytes and the import oracle.
The typed identity loss needs a change upstream in EDC.

The consumer sends `urn:example:buoy-offer` unchanged. The request needs a
policy target. The adapter adds `urn:example:edc-buoy` to a copy of the offer.
The provider resolves the alias to `buoy-v2` and checks both approved policies.
Its EDC policy engine enforces the single `use` permission. The request keeps
the exported format IRI. Only the local flow controller maps it to
`HttpData-PULL`. The consumer reads the address from its vault and checks
the length and SHA-256 of `buoy.txt`.

Both participants must finish the same agreement in `FINALIZED` and the
transfer in `COMPLETED`. The receipt includes both outcomes, the offer binding,
the content digest, denied requests and the [schema checks](schemas/README.md).
The checker reads the eleven successful JSON bodies before any reformatting.
It rejects each body again with its required context removed. It records
body hashes only. Error schemas, counteroffers, termination, suspension,
identity federation and a production data plane remain outside this test.

## Denials

The catalog, initial negotiation and file endpoints each reject a missing
token, a bad signature, a wrong issuer, audience or participant, an expired
token and a valid unauthorized participant. The provider also rejects an
unmapped offer and reads before transfer, under a different agreement and
after completion.

Four more controls bring the total to 29. The inbound size limit rejects an
oversized catalog request with 413. The one-shot adapter rejects a byte-for-byte
replay of the initial request with 409. EDC rejects early verification and
verification by a different registered participant with 400. The provider
checks both native failures and the unchanged negotiation state.
Every control requires its expected HTTP response. A timeout, process failure
or missing receipt fails the run.

## Execution and provenance

`tests/source/catalog.sh` installs the two synthetic products in its existing
disposable cluster, reads the actual enabled controller through an explicitly
scoped Kubernetes service proxy, then runs `tests/source/edc-import.sh`.
The runner verifies the signed v4.0.0 image, chart, source and publisher tuple
before executing that image's packaged exporter with networking disabled.
The consumer reads the exact export bytes and records their SHA-256.

The runner uses one immutable official Maven 3.10.0 / Temurin 17 linux/amd64
toolchain for separate, nonroot and resource-bounded container phases.
Only dependency resolution needs an external network; it uses public Maven Central,
strict checksum checking and a fresh repository without host Maven settings.
When Maven Central refuses the download or takes longer than 90 seconds, it starts
again from Google's public copy (`settings-fallback.xml`).
Before Maven uses any downloaded file, its own plugins included, it compares the file
with `downloads/checksums.sha256`. A changed or unlisted file stops the download.
The complete set and bytes of 126 JARs, including three schema archives, must match `dependencies.sha256`.
Compilation then runs without networking, with the locked JARs read-only and
only its output directory writable. The importer runs offline with both JARs
and compiled classes read-only. No custom image or scanner exception is needed,
and no Java dependency is added to the controller image or its runtime.

The catalog source hash comes from the published [Gradle metadata](https://repo.maven.apache.org/maven2/org/eclipse/edc/dsp-catalog-transform-2025/1.0.0/dsp-catalog-transform-2025-1.0.0.module) for the 1.0.0 source JAR.
The final receipt binds the toolchain reference and observed image ID, importer
source, POM, the settings used, both checksum lists and complete compiled-class manifest.
Artifact fault tests reject missing, changed, extra and special files and
incomplete hash reads before accepting that evidence. The classes and JARs
are checked again after import controls.
Hash verification and receipt generation share the same absolute deadline as
the container phases. Offline delayed-reader controls must time out without
emitting a receipt, and an expired allowance refuses final publication.

The import runs as UID 65532 without networking, capabilities or ambient
credentials, with bounded memory, CPU, processes and one shared deadline.
Only the two existing hash-pinned official contexts can load. Nested and foreign
HTTP(S), file and jar contexts are rejected before invoking a document loader.
Closed-profile checks reject extra scalar values, unsupported graph keywords
and duplicate offer identities before EDC could silently reduce them.
The runner also exercises semantic corruption, real expansion and transformation
failures, malformed/oversized/deep input, special files and symlinks.
A negative control requires importer exit 1 and no receipt; a failed container
launch or timeout cannot pass as a rejected document.

For a local producer fixture from the repository root:

```sh
go run ./tests/dataspace/producer > /tmp/edc-controller-catalog.json
bash tests/source/edc-import.sh /tmp/edc-controller-catalog.json
```

The standalone runner requires Go, Docker, Cosign, Helm, yq, jq, timeout and the
release verifier's normal prerequisites. The local generator uses the real
DCAT handler with an **in-memory Kubernetes reader**. That local path proves
the supplied fixture's producer/export/import behavior, not a live controller
or production rollout. Only the hosted cluster phase supplies the live-snapshot
receipt. Both paths use the same disposable participants.

For an update of a single library, such as one from Dependabot, start with the
failed run. It ends with the lines to change in `downloads/checksums.sha256` and
`dependencies.sha256`. Check that the publisher released that version, and then
make those changes. The next run compares them with Maven Central's files.

When upgrading EDC, resolve the complete runtime graph with the exact Maven
dependency-plugin version in the runner, regenerate the checksum lock from
that graph, regenerate `downloads/checksums.sha256` by adding
`-Daether.artifactResolver.postProcessor.trustedChecksums.record=true` to that command
with an empty, writable `downloads` folder, and check the published dependency/source metadata. Reassess typed
identity losses and the complete independent oracle rather than accepting new
output automatically. The copied official contexts retain their Apache 2.0
license; dependency JARs retain their own embedded notices.
