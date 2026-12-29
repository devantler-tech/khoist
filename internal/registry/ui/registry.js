const appearance = document.querySelector("#appearance");
const systemAppearance = matchMedia("(prefers-color-scheme: dark)");

/** Keep appearance local and optional; denied storage must not prevent inspection. */
function applyAppearance() {
  if (appearance.value === "system") {
    delete document.documentElement.dataset.appearance;
  } else {
    document.documentElement.dataset.appearance = appearance.value;
  }
}

try {
  const saved = localStorage.getItem("data-products.appearance");
  if (saved === "light" || saved === "dark") appearance.value = saved;
} catch {
  // Browser policy may deny storage. System appearance remains available.
}

const grid = document.querySelector("#data-product-grid");
const status = document.querySelector("#registry-status");
const publishGuide = document.querySelector("#publish-guide");
const count = document.querySelector("#product-count");
const interactionTitle = document.querySelector("#interaction-title");
const interactionDescription = document.querySelector(
  "#interaction-description",
);
const search = document.querySelector("#product-search");
const ownerFilter = document.querySelector("#owner-filter");
const kindFilter = document.querySelector("#kind-filter");
const discoveryFilters = document.querySelectorAll(".discovery-filter");
const readinessFilter = document.querySelector("#readiness-filter");
const refresh = document.querySelector("#refresh-products");
const clearFilters = document.querySelector("#clear-filters");
const previous = document.querySelector("#previous-products");
const next = document.querySelector("#next-products");
const cardLimit = 48;
const cardProducts = new WeakMap();
let firstCard = 0;
let remoteSearch = false;
let searchQuery = "";
let searchTimer;
let products = [];
let inventoryLoaded = false;
let documentActive = true;
let selectedKey = "";
let selection = 0;
let discoveryEnabled = false;
let lineageEnabled = false;
const dependencyTrace = DataProductLineage.create({
  navigate: key => navigateProduct(key, true),
  linkFor: key => {
    const [namespace, name] = key.split("/");
    return productURL({namespace, name}).href;
  },
  boundedJSON,
});
let continuation = "";
let catalogNamespace = "";
let inventoryComplete = false;
let rejectedProducts = 0;
let pageFailure = "";
let inventoryRequest = 0;
let inventoryRead = null;
let selectedRead = null;
let selectedDescriptor = null;
const more = document.querySelector("#load-more");
const scope = document.querySelector("#discovery-scope");
const namespace = document.querySelector("#namespace-filter");
const selectionStatus = document.querySelector("#selection-status");
const back = document.querySelector("#back-to-products");
let catalogPosition = null;
const copyStatus = document.querySelector("#copy-status");
const manualAPI = document.querySelector("#manual-api");
let copyRequest = 0;
applyAppearance();
systemAppearance.addEventListener("change", applyAppearance);
appearance.addEventListener("change", () => {
  applyAppearance();
  try {
    localStorage.setItem("data-products.appearance", appearance.value);
  } catch {
    // The current choice still works when it cannot be retained.
  }
});

/** Links are publisher metadata: expose only absolute, credential-free HTTPS destinations. */
function publicURL(value) {
  try {
    return DataProductMetadata.validateURL(value).href;
  } catch {
    return null;
  }
}

function resetCopy() {
  ++copyRequest;
  copyStatus.textContent = "";
  manualAPI.hidden = true;
  manualAPI.value = "";
}

/** Copy only the explicit public destination. If browser policy denies access, select it for manual copying. */
async function copyAPI(url) {
  resetCopy();
  const request = copyRequest;
  try {
    await navigator.clipboard.writeText(url);
    if (request === copyRequest) copyStatus.textContent = "API URL copied.";
  } catch {
    if (request !== copyRequest) return;
    copyStatus.textContent = "Clipboard unavailable. Copy the selected API URL manually.";
    manualAPI.value = url;
    manualAPI.hidden = false;
    manualAPI.focus();
    manualAPI.select();
  }
}

/** Render ownership and published interfaces without interpreting descriptor text as markup. */
function showDetails(product) {
  resetCopy();
  document.querySelector("#product-metadata").hidden = false;
  document.querySelector("#product-owner").textContent = product.owner.name;
  document.querySelector("#product-version").textContent = product.version;
  document.querySelector("#product-namespace").textContent = product.namespace;
  document.querySelector("#product-readiness").textContent = product.ready
    ? "Ready"
    : "Not ready";
  const readiness = document.querySelector("#readiness-detail");
  readiness.hidden = product.ready;
  readiness.textContent = `${product.readiness.reason}: ${product.readiness.message}`;
  showHealth(product);
  document.querySelector("#descriptor-actions").hidden = !discoveryEnabled;
  if (discoveryEnabled) {
    document.querySelector("#product-link").href = productURL(product).href;
    selectedDescriptor = product;
  }
  const list = document.querySelector("#product-interfaces");
  list.replaceChildren();
  document.querySelector("#interfaces-detail").hidden =
    !product.outputs?.length;
  for (const output of product.outputs || []) {
    const item = document.createElement("li");
    const name = document.createElement("strong");
    name.textContent = output.name;
    const meta = document.createElement("span");
    meta.className = "interface-meta";
    meta.textContent = output.mediaType ? `${output.protocol} (${output.mediaType})` : output.protocol;
    item.append(name, meta);
    for (const [kind, label, value] of [
      ["api", "Open API", output.url],
      ["contract", "View contract", output.contractUrl],
    ]) {
      const url = publicURL(value);
      if (!url) continue;
      const link = document.createElement("a");
      link.textContent = label;
      link.setAttribute("aria-label", `${label} for ${output.name} (opens in a new tab)`);
      link.href = url;
      link.target = "_blank";
      link.rel = "noopener noreferrer";
      link.dataset.kind = kind;
      item.append(link);
      if (discoveryEnabled && kind === "api") {
        const copy = document.createElement("button");
        copy.type = "button";
        copy.className = "text-button copy-api";
        copy.textContent = "Copy API URL";
        copy.setAttribute("aria-label", `Copy API URL for ${output.name}`);
        copy.addEventListener("click", () => copyAPI(url));
        item.append(copy);
      }
    }
    list.append(item);
  }
}

/** Health is a point-in-time observation; absent or stale checks never appear healthy. */
function showHealth(product) {
  const section = document.querySelector("#health-detail");
  section.hidden = !discoveryEnabled || !product.health;
  const list = document.querySelector("#product-health");
  list.replaceChildren();
  if (section.hidden) return;
  document.querySelector("#health-generation").textContent =
    `Product generation ${product.generation}. Readiness observed at generation ${product.observedGeneration}.`;
  const labels = {source: "Source", connector: "Connector", contracts: "Contracts", composition: "Composition"};
  const states = {ready: "Ready", "not-ready": "Not ready", stale: "Stale", unobserved: "Unobserved", disabled: "Disabled", "not-applicable": "Not applicable"};
  for (const [key, label] of Object.entries(labels)) {
    const check = product.health[key];
    const item = document.createElement("li");
    const name = document.createElement("strong");
    name.textContent = `${label} · ${states[check?.state] || "Unobserved"}`;
    const detail = document.createElement("span");
    detail.textContent = check
      ? `${check.message} Observed generation ${check.observedGeneration}; current generation ${check.generation}.`
      : "No observation is available.";
    item.append(name, detail);
    list.append(item);
  }
}

/** A product link contains catalog identity only, never a publisher URL or session. */
function productURL(product) {
  const url = new URL(location.href);
  url.searchParams.set("product", `${product.namespace}/${product.name}`);
  return url;
}

/** Match the bounded Kubernetes DNS subdomain identity used by exact lookup. */
function validProductName(value) {
  return typeof value === "string" && value.length <= 253 &&
    /^[a-z0-9](?:[-a-z0-9]*[a-z0-9])?(?:\.[a-z0-9](?:[-a-z0-9]*[a-z0-9])?)*$/.test(value);
}

/** Validate route identities before making any exact-name request. */
function routeKey() {
  const parameters = new URLSearchParams(location.search);
  const value = parameters.get("product");
  if (value === null) return null;
  if (parameters.getAll("product").length !== 1) return false;
  const components = value.split("/");
  return components.length === 2 &&
    /^[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?$/.test(components[0]) &&
    validProductName(components[1]) ? value : false;
}

/** Cancel outstanding reads and withdraw descriptors before navigation or refresh. */
function clearSelection() {
  back.hidden = true;
  resetCopy();
  document.querySelector("#product-interfaces").replaceChildren();
  selectedRead?.abort();
  selectedRead = null;
  dependencyTrace.reset();
  ++selection;
  selectedKey = "";
  selectedDescriptor = null;
  selectionStatus.hidden = true;
  for (const id of ["product-metadata", "readiness-detail", "interfaces-detail", "composition-detail", "health-detail", "descriptor-actions"])
    document.getElementById(id).hidden = true;
  document.querySelectorAll(".product-card").forEach(card => card.setAttribute("aria-pressed", "false"));
  interactionTitle.textContent = "Select a product";
  interactionDescription.textContent = "Inspect ownership, readiness and published APIs.";
}

/** Retain only the originating card's identity and position within this document. */
function openCard(product, button) {
  // Legacy products have no exact-link route to return from.
  if (!discoveryEnabled) {
    selectProduct(product);
    return;
  }
  const key = button.dataset.key;
  catalogPosition = {key, top: button.getBoundingClientRect().top};
  history.scrollRestoration = "manual";
  navigateProduct(key, true);
}

function restoreCatalog() {
  clearSelection();
  const card = [...grid.children].find(button => button.dataset.key === catalogPosition?.key);
  if (!card) {
    search.focus();
    return;
  }
  card.focus({preventScroll: true});
  scrollBy(0, card.getBoundingClientRect().top - catalogPosition.top);
  card.scrollIntoView({block: "nearest"});
}

function backToProducts() {
  if (history.state?.fromCatalog) {
    history.back();
    return;
  }
  // A direct link has no earlier catalog entry. Stay in the registry.
  const url = new URL(location.href);
  url.searchParams.delete("product");
  history.replaceState(null, "", url);
  restoreCatalog();
}

function showSelectionError(message) {
  selectionStatus.textContent = message;
  selectionStatus.hidden = false;
  selectionStatus.focus();
}

/** Re-read a linked product; cached cards never establish its current observations. */
async function navigateProduct(key, push = false) {
  if (!documentActive) return;
  clearSelection();
  const selected = selection;
  if (push && key) {
    const [namespace, name] = key.split("/");
    const url = productURL({namespace, name});
    if (url.href !== location.href) history.pushState({fromCatalog: routeKey() === null}, "", url);
  }
  if (key === null) return;
  back.hidden = false;
  selectionStatus.hidden = false;
  if (key === false) {
    showSelectionError("This product link is invalid. Select a product from the catalog.");
    return;
  }
  selectionStatus.textContent = "Loading selected product…";
  const [namespace, name] = key.split("/");
  selectedRead = new AbortController();
  const signal = AbortSignal.any([selectedRead.signal, AbortSignal.timeout(10000)]);
  try {
    const response = await fetch(`/api/v2/products/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`, {
      cache: "no-store", credentials: "same-origin", signal,
    });
    if (selected !== selection) return;
    if (!response.ok) {
      if (response.status === 404) throw new Error("This product is no longer available. Select another product.");
      throw new Error("Could not load the selected product. Open its link again or select it to retry.");
    }
    const product = DataProductDescriptor.validate(await boundedJSON(response, 65536));
    if (selected !== selection) return;
    if (`${product.namespace}/${product.name}` !== key)
      throw new Error("The registry returned an invalid product descriptor.");
    selectionStatus.hidden = true;
    await selectProduct(product);
  } catch (error) {
    if (selected !== selection) return;
    showSelectionError(error.message);
  }
}

/** Render declared references and current observations as inert text, including untrusted owner metadata. */
function showLineage(product) {
  const section = document.querySelector("#composition-detail");
  const list = document.querySelector("#product-lineage");
  list.replaceChildren();
  section.hidden = !product.inputs?.length;
  document.querySelector("#composition-status").textContent =
    product.composition
      ? `${product.composition.reason}: ${product.composition.message}`
      : "Composition has not been observed. These are the declared input references.";
  for (const input of product.inputs || []) {
    const edge = product.lineage?.find(
      (candidate) => candidate.name === input.name,
    );
    const ref = edge?.productRef || input.productRef;
    const item = document.createElement("li");
    const title = document.createElement("strong");
    title.textContent = `${input.name} ← ${ref.namespace || product.namespace}/${ref.name} · ${ref.output}`;
    const detail = document.createElement("span");
    detail.textContent = edge
      ? `${edge.version || "Version unobserved"} · ${edge.owner?.name || "Owner unobserved"} · ${edge.reason}`
      : "Not observed";
    item.append(title, detail);
    const targetNamespace = ref.namespace || product.namespace;
    if (discoveryEnabled && edge?.ready === true && edge.reason === "InputReady" &&
        product.health?.composition?.state === "ready" &&
        product.health.composition.observedGeneration === product.generation &&
        product.health.composition.generation === product.generation &&
        ref.name === input.productRef.name && ref.output === input.productRef.output &&
        targetNamespace === (input.productRef.namespace || product.namespace) &&
        targetNamespace === product.namespace &&
        validProductName(ref.name)) {
      const link = document.createElement("a");
      link.className = "lineage-link";
      link.textContent = "Open upstream product";
      link.href = productURL({namespace: targetNamespace, name: ref.name}).href;
      link.addEventListener("click", event => {
        if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        navigateProduct(`${targetNamespace}/${ref.name}`, true);
      });
      item.append(link);
    }
    if (input.contract) {
      const requirement = document.createElement("span");
      requirement.textContent = `Requires ${input.contract.protocol} from ${input.contract.minimumVersion} within the same major; major zero requires an exact match.`;
      item.append(requirement);
    }
    list.append(item);
  }
}

/** Inspect public metadata; published endpoints are opened only by explicit link actions. */
function selectProduct(product) {
  if (!documentActive) return;
  selectedRead?.abort();
  selectedRead = new AbortController();
  dependencyTrace.select(product, discoveryEnabled && lineageEnabled);
  ++selection;
  selectedKey = `${product.namespace}/${product.name}`;
  document.querySelectorAll(".product-card").forEach((card) => {
    card.setAttribute("aria-pressed", String(card.dataset.key === selectedKey));
  });

  interactionTitle.textContent = product.displayName;
  back.hidden = !discoveryEnabled;
  showDetails(product);
  showLineage(product);
  interactionDescription.textContent = product.description;
  interactionTitle.focus({ preventScroll: true });
  if (discoveryEnabled || matchMedia("(max-width: 52rem)").matches)
    interactionTitle.scrollIntoView({ block: "start" });
}

/** Build a selectable metadata card; selection grants no publisher execution or data access. */
function productCard(product) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "product-card";
  cardProducts.set(button, product);
  button.setAttribute(
    "aria-pressed",
    String(selectedKey === `${product.namespace}/${product.name}`),
  );
  button.dataset.ready = String(product.ready);
  button.dataset.key = `${product.namespace}/${product.name}`;

  const copy = document.createElement("span");
  const name = document.createElement("span");
  name.className = "product-name";
  name.textContent = product.displayName;
  const description = document.createElement("span");
  description.className = "product-description";
  description.textContent = product.description;
  copy.append(name, description);

  const summary = document.createElement("span");
  summary.className = "product-summary";
  const owner = document.createElement("span");
  owner.textContent = product.owner.name;
  const readiness = document.createElement("span");
  readiness.className = "readiness";
  readiness.textContent = product.ready ? "Ready" : "Not ready";
  summary.append(owner, readiness);

  button.append(copy, summary);
  button.setAttribute("aria-label", `${product.displayName}, ${button.dataset.key}, ${product.owner.name}, ${readiness.textContent}`);
  button.addEventListener("click", () => openCard(product, button));
  return button;
}

/** Only registries advertising search can apply these filters beyond the loaded pages. */
function filters() {
  const query = new URLSearchParams();
  if (search.value.trim()) query.set("q", search.value.trim());
  if (ownerFilter.value.trim()) query.set("owner", ownerFilter.value.trim());
  if (kindFilter.value) query.set("kind", kindFilter.value);
  if (readinessFilter.value !== "all") query.set("readiness", readinessFilter.value);
  return query.toString();
}

function localMatches() {
  const term = search.value.trim().toLowerCase();
  const owner = ownerFilter.value.trim().toLowerCase();
  return products.filter((product) => {
    const text = [
      product.displayName,
      product.description,
      product.owner.name,
      product.namespace,
      product.name,
      `${product.namespace}/${product.name}`,
      product.id,
    ]
      .join(" ")
      .toLowerCase();
    return (
      text.includes(term) &&
      (!owner || product.owner.name.toLowerCase().includes(owner)) &&
      (!kindFilter.value || product.outputs?.some(output => output.protocol === kindFilter.value)) &&
      (readinessFilter.value === "all" ||
        product.ready === (readinessFilter.value === "ready"))
    );
  });
}

/** Keep an expired cursor or partial local search distinct from a complete result. */
function scopeMessage() {
  if (!inventoryComplete && !continuation)
    return "Discovery is incomplete. Refresh products to restart.";
  if (searchQuery)
    return continuation ? "More matches are available." : "Search finished in this namespace scope.";
  if (inventoryComplete)
    return rejectedProducts ? "Discovery finished for this namespace scope." : "All products in this namespace scope are loaded.";
  if (remoteSearch) return "More products are available. Filters search the entire namespace scope.";
  return `Search covers ${products.length} loaded ${products.length === 1 ? "product" : "products"}. More products are available.`;
}

function emptyMessage() {
  if (searchQuery || products.length) {
    if (inventoryComplete) return "No products match these filters. Clear filters to see all products.";
    return continuation
      ? "No products match among loaded products. Load more or clear filters."
      : "Search is incomplete. Refresh products to restart.";
  }
  if (!inventoryComplete) return "No products on this page. Discovery is incomplete.";
  return rejectedProducts ? "No valid product descriptors are available in this scope." : "No products have been published in this scope.";
}

/** Mount at most three discovery pages. Keep earlier matches reachable without another request. */
function filterProducts() {
  const active = filters();
  const filtered = remoteSearch || !active ? products : localMatches();
  if (firstCard >= filtered.length) firstCard = Math.max(0, firstCard - cardLimit);
  const end = discoveryEnabled ? Math.min(firstCard + cardLimit, filtered.length) : filtered.length;
  // Appending a page must not remount earlier cards. A repeated key with new metadata still replaces its card.
  const rows = filtered.slice(firstCard, end);
  while (grid.childElementCount > rows.length) grid.lastElementChild.remove();
  rows.forEach((product, index) => {
    const card = grid.children[index];
    if (!card) grid.append(productCard(product));
    else if (cardProducts.get(card) !== product) card.replaceWith(productCard(product));
  });
  previous.hidden = firstCard === 0;
  next.hidden = end === filtered.length;
  more.hidden = !continuation || !next.hidden;
  const total = `${products.length} ${products.length === 1 ? "product" : "products"}`;
  count.textContent =
    filtered.length === products.length
      ? total
      : `${filtered.length} of ${total}`;
  if (discoveryEnabled && filtered.length > cardLimit)
    count.textContent = `${firstCard + 1}–${end} of ${filtered.length} products`;
  clearFilters.hidden = !active;
  scope.hidden = !discoveryEnabled;
  scope.textContent = scopeMessage();
  if (rejectedProducts)
    scope.textContent += ` ${rejectedProducts} ${rejectedProducts === 1 ? "product omitted" : "products omitted"}: public metadata is invalid or too large. Ask the publisher to correct it.`;
  status.textContent = [filtered.length ? "" : emptyMessage(), pageFailure].filter(Boolean).join(" ");
  publishGuide.hidden = Boolean(active || catalogNamespace || products.length || !inventoryComplete || rejectedProducts || pageFailure);
}

function moveCards(direction) {
  firstCard += direction * cardLimit;
  filterProducts();
  grid.firstElementChild?.focus();
}

/** Cancel obsolete searches immediately, including a continuation from the previous filters. */
function changeFilters(event) {
  if (!documentActive || !inventoryLoaded) return;
  const query = filters();
  if (remoteSearch && query === searchQuery) return;
  firstCard = 0;
  if (!remoteSearch) {
    filterProducts();
    return;
  }
  clearTimeout(searchTimer);
  inventoryRead?.abort();
  ++inventoryRequest;
  inventoryRead = new AbortController();
  searchQuery = query;
  products = [];
  continuation = pageFailure = "";
  inventoryComplete = false;
  rejectedProducts = 0;
  grid.replaceChildren();
  more.disabled = false;
  more.hidden = previous.hidden = next.hidden = scope.hidden = publishGuide.hidden = true;
  clearFilters.hidden = !query;
  count.textContent = "Loading…";
  status.textContent = query ? "Searching products…" : "Loading products…";
  searchTimer = setTimeout(() => loadPage(true), query && event?.type === "input" ? 200 : 0);
}

/** Without discovery, offer the filters the legacy catalog always had. */
function showDiscoveryFilters() {
  for (const field of discoveryFilters) field.hidden = !discoveryEnabled;
  search.placeholder = discoveryEnabled ? "Name or keyword" : "Name, owner or keyword";
  if (!discoveryEnabled) ownerFilter.value = kindFilter.value = "";
}

/** Validate the page's bounded omission indicator before committing inventory state. */
function validDiscoveryPage(collection) {
  if (!collection || typeof collection !== "object" ||
      Object.keys(collection).length !== 4 ||
      !["apiVersion", "products", "rejected", "continue"].every(key => Object.hasOwn(collection, key)))
    return false;
  if (!(collection.apiVersion === "data-product-discovery/v1" && Array.isArray(collection.products) &&
    Number.isInteger(collection.rejected) && collection.rejected >= 0 &&
    collection.rejected <= 100 && collection.products.length + collection.rejected <= 100 &&
    typeof collection.continue === "string" && collection.continue.length <= 16384 &&
    /^[A-Za-z0-9_-]*$/.test(collection.continue))) return false;
  try {
    collection.products = collection.products.map(product => DataProductDescriptor.validate(product));
    return !catalogNamespace || collection.products.every(product => product.namespace === catalogNamespace);
  } catch { return false; }
}

/** Bound bytes before decoding strict UTF-8 and JSON; unsupported response text is never rendered. */
async function boundedJSON(response, maximum) {
  if (!response.body) throw new Error("The registry returned an empty response.");
  const reader = response.body.getReader();
  const chunks = [];
  let bytes = 0;
  try {
    for (;;) {
      const {value, done} = await reader.read();
      if (done) break;
      bytes += value.byteLength;
      if (bytes > maximum) throw new Error("The registry response exceeds its public metadata limit.");
      chunks.push(value);
    }
  } finally { await reader.cancel(); }
  const data = new Uint8Array(bytes);
  let offset = 0;
  for (const chunk of chunks) { data.set(chunk, offset); offset += chunk.byteLength; }
  try {
    return DataProductDescriptor.parseJSON(new TextDecoder("utf-8", {fatal: true}).decode(data), maximum);
  } catch { throw new Error("The registry returned invalid public metadata."); }
}

/** Refresh withdraws selected metadata before re-reading observations; failures remain retryable. */
async function loadProducts() {
  if (!documentActive) return;
  clearTimeout(searchTimer);
  catalogPosition = null;
  inventoryRead?.abort();
  inventoryRead = new AbortController();
  const signal = milliseconds => AbortSignal.any([inventoryRead.signal, AbortSignal.timeout(milliseconds)]);
  const request = ++inventoryRequest;
  refresh.disabled = true;
  clearSelection();
  continuation = "";
  inventoryComplete = false;
  discoveryEnabled = false;
  lineageEnabled = false;
  firstCard = 0;
  searchQuery = "";
  remoteSearch = false;
  previous.hidden = next.hidden = true;
  document.querySelector("#catalog-scope").hidden = true;
  scope.hidden = true;
  scope.textContent = "";
  rejectedProducts = 0;
  pageFailure = "";
  more.hidden = true;
  more.disabled = false;
  catalogNamespace = namespace.value.trim();
  grid.replaceChildren();
  products = [];
  inventoryLoaded = false;
  count.textContent = "Loading…";
  status.textContent = "Loading products…";
  publishGuide.hidden = true;
  let configurationReady = false;
  try {
    const configurationResponse = await fetch("/api/v1/workspace-config", {cache: "no-store", signal: signal(5000)});
    if (!configurationResponse.ok) throw new Error("Workspace settings are unavailable.");
    const configuration = await boundedJSON(configurationResponse, 4096);
    if (request !== inventoryRequest) return;
    discoveryEnabled = configuration.discoveryEnabled === true;
    lineageEnabled = configuration.lineageEnabled === true;
    configurationReady = true;
    document.querySelector("#catalog-scope").hidden = !discoveryEnabled;
    showDiscoveryFilters();
    if (discoveryEnabled) navigateProduct(routeKey());
    // Sixteen 64 KiB descriptors leave room inside the 2 MiB response bound.
    const query = new URLSearchParams({limit: "16"});
    if (catalogNamespace) query.set("namespace", catalogNamespace);
    const endpoint = discoveryEnabled ? `/api/v2/products?${query}` : "/api/v1/products";
    const response = await fetch(endpoint, {
      headers: { Accept: "application/json" },
      cache: "no-store",
      signal: signal(10000),
    });
    if (request !== inventoryRequest) return;
    if (!discoveryEnabled && response.status === 413) {
      count.textContent = "Unavailable";
      status.textContent = "This catalog is too large for legacy browsing. Ask the operator to enable paged discovery.";
      return;
    }
    if (!response.ok) {
      throw new Error(`registry returned ${response.status}`);
    }

    const collection = await boundedJSON(response, 2 * 1024 * 1024);
    if (request !== inventoryRequest) return;
    if (!Array.isArray(collection.products) ||
        (discoveryEnabled && !validDiscoveryPage(collection)))
      throw new Error("Invalid product inventory");
    products = collection.products;
    rejectedProducts = discoveryEnabled ? collection.rejected : 0;
    continuation = discoveryEnabled ? collection.continue || "" : "";
    inventoryComplete = !continuation;
    more.hidden = !continuation;
    inventoryLoaded = true;
    remoteSearch = !inventoryComplete && discoveryEnabled && response.headers.get("X-Khoist-Search") === "v1";
    refresh.disabled = false;
    if (remoteSearch && filters()) changeFilters();
    else filterProducts();
  } catch (error) {
    if (request !== inventoryRequest) return;
    count.textContent = "Unavailable";
    status.textContent = configurationReady
      ? "Could not load products. Use Refresh products to retry."
      : "Workspace settings are unavailable. Reload this page, or use Refresh products to retry.";
    console.error(error);
  } finally {
    if (request === inventoryRequest) refresh.disabled = false;
  }
}

/** Continue the matching catalog only. On failure keep the current results and retry cursor. */
async function loadPage(first = false) {
  if (!documentActive) return;
  if ((!first && !continuation) || more.disabled) return;
  const request = inventoryRequest;
  const query = new URLSearchParams(searchQuery || "limit=16");
  if (continuation) query.set("continue", continuation);
  if (catalogNamespace) query.set("namespace", catalogNamespace);
  const endpoint = searchQuery ? "/api/v2/search" : "/api/v2/products";
  more.disabled = true;
  try {
    const response = await fetch(`${endpoint}?${query}`, {
      cache: "no-store", signal: AbortSignal.any([inventoryRead.signal, AbortSignal.timeout(10000)]),
    });
    if (request !== inventoryRequest) return;
    if (!response.ok) {
      if (response.status === 410) {
        continuation = "";
        more.hidden = true;
        throw new Error("The catalog page expired. Use Refresh products to restart discovery.");
      }
      throw new Error("Could not load more products. Use Load more products to retry.");
    }
    const collection = await boundedJSON(response, 2 * 1024 * 1024);
    if (request !== inventoryRequest) return;
    if (!validDiscoveryPage(collection) || (searchQuery && collection.products.length > 16))
      throw new Error("The registry returned an invalid catalog page. Use Refresh products to restart.");
    const previousCount = grid.childElementCount;
    products = [...new Map([...products, ...collection.products].map(product => [`${product.namespace}/${product.name}`, product])).values()];
    rejectedProducts += collection.rejected;
    continuation = collection.continue || "";
    inventoryComplete = !continuation;
    pageFailure = "";
    if (previousCount === cardLimit) firstCard += cardLimit;
    filterProducts();
    if (!first && (document.activeElement === document.body || document.activeElement === more))
      grid.children[previousCount % cardLimit]?.focus();
  } catch (error) {
    if (request === inventoryRequest) {
      if (first) {
        count.textContent = "Unavailable";
        status.textContent = "Could not load products. Change the filters or use Refresh products to retry.";
        return;
      }
      pageFailure = error.message;
      filterProducts();
    }
  } finally {
    if (request === inventoryRequest) more.disabled = false;
  }
}

/** Download only the observed public descriptor, with its snapshot semantics unchanged. */
function saveDescriptor() {
  if (!discoveryEnabled || !selectedDescriptor) return;
  const url = URL.createObjectURL(new Blob([JSON.stringify(selectedDescriptor)], {type: "application/json"}));
  const link = document.createElement("a");
  link.href = url;
  link.download = `${selectedDescriptor.namespace}-${selectedDescriptor.name}.json`;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

search.addEventListener("input", changeFilters);
ownerFilter.addEventListener("input", changeFilters);
kindFilter.addEventListener("change", changeFilters);
readinessFilter.addEventListener("change", changeFilters);
previous.addEventListener("click", () => moveCards(-1));
next.addEventListener("click", () => moveCards(1));
refresh.addEventListener("click", loadProducts);
more.addEventListener("click", () => loadPage());
document.querySelector("#export-descriptor").addEventListener("click", saveDescriptor);
document.querySelector("#catalog-scope").addEventListener("submit", event => {
  event.preventDefault();
  const value = namespace.value.trim();
  if (value && !/^[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?$/.test(value)) {
    status.textContent = "Enter a valid namespace or leave it empty for all namespaces.";
    return;
  }
  loadProducts();
});
back.addEventListener("click", backToProducts);
addEventListener("popstate", () => {
  if (!documentActive || !discoveryEnabled) return;
  const key = routeKey();
  if (key === null) restoreCatalog();
  else navigateProduct(key);
});
/** A persisted history entry cannot retain an observed product, trace, cursor or pending read. */
addEventListener("pagehide", () => {
  documentActive = false;
  clearTimeout(searchTimer);
  catalogPosition = null;
  inventoryRead?.abort();
  inventoryRead = null;
  ++inventoryRequest;
  clearSelection();
  products = [];
  inventoryLoaded = inventoryComplete = false;
  searchQuery = "";
  continuation = "";
  grid.replaceChildren();
  previous.hidden = next.hidden = more.hidden = scope.hidden = true;
  refresh.disabled = false;
  count.textContent = "Unavailable";
  status.textContent = "Refresh products to read the current catalog.";
  publishGuide.hidden = true;
});
addEventListener("pageshow", event => {
  documentActive = true;
  if (event.persisted) loadProducts();
});
clearFilters.addEventListener("click", () => {
  search.value = "";
  ownerFilter.value = kindFilter.value = "";
  readinessFilter.value = "all";
  changeFilters();
  search.focus();
});
loadProducts();
