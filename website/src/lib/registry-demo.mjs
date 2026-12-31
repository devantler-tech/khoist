import { parseAllDocuments } from "yaml";

const productOrder = ["coastal-summary", "harbour", "weather"];

export function parseRegistryDemo(source) {
  const declarations = new Map();
  for (const document of parseAllDocuments(source)) {
    if (document.errors.length > 0) throw document.errors[0];
    const { kind, metadata, spec } = document.toJS();
    if (kind === "DataProduct") declarations.set(metadata.name, spec);
  }

  return productOrder.map((id) => {
    const spec = declarations.get(id);
    if (!spec) throw new Error(`Missing example DataProduct ${id}`);

    return {
      id,
      name: spec.name,
      description: spec.description,
      owner: spec.owner.name,
      version: spec.version,
      inputs: (spec.inputs ?? []).map(({ name, productRef, contract }) => ({
        name,
        productId: productRef.name,
        output: productRef.output,
        protocol: contract?.protocol,
        minimumVersion: contract?.minimumVersion,
      })),
      outputs: spec.outputs.map(({ name, protocol, url, contractUrl }) => ({
        name,
        protocol,
        endpointPath: new URL(url).pathname,
        contractPath: new URL(contractUrl).pathname,
      })),
    };
  });
}
