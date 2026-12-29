# DSP 2025-1 wire schemas

The checker validates 11 JSON bodies from a successful exchange. Four more
schemas define the dataset, contract, context and data address used by those
bodies. [checksums.sha256](checksums.sha256) pins each file. All schemas use
the [Apache License, Version 2.0](../../../../internal/dataspace/testdata/dsp-2025-1-err2/LICENSE).

## Eclipse Dataspace Testkit

The checker reads these entries from the DSP TCK 1.0.3 runtime JARs on Maven
Central. The links point to the exact archives.

| JAR                                                                                                                                                                       | SHA-256                                                            |
|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------|--------------------------------------------------------------------|
| [dsp-catalog-1.0.3.jar](https://repo.maven.apache.org/maven2/org/eclipse/dataspacetck/dsp/dsp-catalog/1.0.3/dsp-catalog-1.0.3.jar)                                        | `b65a0c2c3ce65eba1d9b9aa23e17278c52101078eaf06070419a645c5d1faecb` |
| [dsp-contract-negotiation-1.0.3.jar](https://repo.maven.apache.org/maven2/org/eclipse/dataspacetck/dsp/dsp-contract-negotiation/1.0.3/dsp-contract-negotiation-1.0.3.jar) | `0bc20d8fdbc94eb31c6f8982f8682a4cd870bf01d2d0f195b636e8c2f771eb4e` |
| [dsp-transfer-process-1.0.3.jar](https://repo.maven.apache.org/maven2/org/eclipse/dataspacetck/dsp/dsp-transfer-process/1.0.3/dsp-transfer-process-1.0.3.jar)             | `5615c8d3411bb562ed43c29255185e04da5bc7e057c62284ea6d059fa2ce5fac` |

| JAR                        | Entries used                                                                                                                                                                                                                                                                              |
|----------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `dsp-catalog`              | `catalog/catalog-request-message-schema.json`                                                                                                                                                                                                                                             |
| `dsp-contract-negotiation` | `negotiation/contract-request-message-schema.json`, `negotiation/contract-negotiation-schema.json`, `negotiation/contract-agreement-message-schema.json`, `negotiation/contract-agreement-verification-message-schema.json`, `negotiation/contract-negotiation-event-message-schema.json` |
| `dsp-transfer-process`     | `transfer/transfer-request-message-schema.json`, `transfer/transfer-process-schema.json`, `transfer/transfer-start-message-schema.json`, `transfer/data-address-schema.json`                                                                                                              |

The exchange omits dataset requests, counteroffers, negotiation errors and
termination. The checker skips the corresponding schemas in the JARs.

Each JAR includes the same `META-INF/NOTICE.md` for the
[Eclipse Dataspace Testkit](https://projects.eclipse.org/projects/technology.dataspacetck).
It credits the Eclipse Dash, Tools for Committers project.
All content is the property of the respective authors or their employers.
Eclipse Dataspace Testkit and its logo are trademarks of the Eclipse Foundation.
Eclipse and the Eclipse Logo are registered trademarks of the Eclipse Foundation.

## Dataspace Protocol 2025-1-err2

Copyright © 2026 The Eclipse Foundation AISBL.

The checker uses the existing [release fixtures](../../../../internal/dataspace/testdata/dsp-2025-1-err2/README.md)
for `catalog-schema.json`, `dataset-schema.json`, `contract-schema.json` and
`context-schema.json`. These share schema IDs with the JAR copies. Line 35 of
the TCK contract schema sets `items` to `"string"`, which fails JSON Schema
draft 2019-09 validation. The release uses `{"type": "string"}` there.
The release catalog refers to `AbstractDataset` where the TCK refers to
`Resource`, so the catalog and dataset schemas must stay together.
The context schemas are identical.

The JARs lack [transfer-completion-message-schema.json](../../../../internal/dataspace/testdata/dsp-2025-1-err2/transfer-completion-message-schema.json).
The file comes from the [release source](https://github.com/eclipse-dataspace-protocol-base/DataspaceProtocol/blob/d7d810b276f5f5710ff7a53bff630e2845cc0105/artifacts/src/main/resources/transfer/transfer-completion-message-schema.json)
at tag `2025-1-err2`, commit `d7d810b276f5f5710ff7a53bff630e2845cc0105`.
Its SHA-256 is `c32976f0c329c07ba7b9ab97234c6966480f2ae53d33d74ed1d706abd3c14d6d`.
The file ends at the closing brace without a trailing newline.
