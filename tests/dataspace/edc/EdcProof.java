import com.fasterxml.jackson.databind.ObjectMapper;
import jakarta.ws.rs.GET;
import jakarta.ws.rs.HeaderParam;
import jakarta.ws.rs.core.Response;
import okhttp3.Interceptor;
import okhttp3.MediaType;
import okhttp3.Request;
import okhttp3.RequestBody;
import okio.Buffer;
import org.eclipse.edc.connector.controlplane.catalog.spi.Catalog;
import org.eclipse.edc.connector.controlplane.catalog.spi.CatalogRequestMessage;
import org.eclipse.edc.controlplane.ProtocolRemoteMessage;

import java.io.IOException;
import java.io.OutputStream;
import java.io.PrintStream;
import java.net.URI;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardOpenOption;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.function.BooleanSupplier;

import static java.nio.charset.StandardCharsets.UTF_8;
import static org.eclipse.edc.protocol.dsp.spi.type.Dsp2025Constants.DATASPACE_PROTOCOL_HTTP_V_2025_1;

/** One role per JVM. Only the provider has the export and the reference file. */
public final class EdcProof {
    private static final URI SELLER = ProofIdentity.providerBase().resolve("/2025-1");
    private static final URI BUYER = ProofIdentity.consumerBase().resolve("/2025-1");
    private static final String PROVIDER = "urn:example:provider";
    private static final String CONSUMER = "urn:example:consumer";
    private static final String OTHER = "urn:example:other";
    private static final String DATA = "urn:example:data";
    private static final String REFERENCE = "53c2eeed8674c0adec4cbdb6014e862999822f57ce6ffb7e7f66d7cebb7e78e8";
    private static final ObjectMapper JSON = new ObjectMapper();
    private static final Path WIRE = Path.of("/wire");
    private final List<String> denied = new ArrayList<>();
    private final CountDownLatch closedRead = new CountDownLatch(1);
    private final ProofIdentity identity;
    private final DspHttp http;
    private final Peer peer;
    private final byte[] data;

    private EdcProof(boolean provider, ProofIdentity identity, DspHttp http, byte[] data) {
        this.identity = identity;
        this.http = http;
        this.data = data;
        peer = new Peer(provider, identity, SELLER, BUYER, http.dispatcher);
    }

    private static void require(boolean valid) {
        if (!valid) throw new IllegalStateException("wire assertion failed");
    }

    private static void await(BooleanSupplier condition) throws Exception {
        long end = System.nanoTime() + TimeUnit.SECONDS.toNanos(18);
        while (!condition.getAsBoolean()) {
            require(System.nanoTime() < end);
            Thread.sleep(25);
        }
    }

    private static Catalog imported(byte[] bytes, Path contexts, Path expected) {
        try (var receipt = new PrintStream(OutputStream.nullOutputStream())) {
            return EdcImport.verify(bytes, contexts, expected, receipt);
        }
    }

    public static void main(String[] args) {
        try {
            run(args);
        } catch (Exception failure) {
            System.err.println("EDC exchange failed (" + failure.getClass().getSimpleName() + ")");
            System.exit(1);
        }
    }

    private static void run(String[] args) throws Exception {
        require(args.length == 6 && List.of("provider", "consumer").contains(args[0]));
        var output = System.out;
        Map<String, Object> result;
        try (var quiet = new PrintStream(OutputStream.nullOutputStream())) {
            System.setOut(quiet);
            try {
                result = exchange(args);
            } finally {
                System.setOut(output);
            }
        }
        output.println(JSON.writeValueAsString(result));
    }

    private static Map<String, Object> exchange(String[] args) throws Exception {
        java.util.logging.Logger.getLogger("").setLevel(java.util.logging.Level.SEVERE);
        boolean provider = args[0].equals("provider");
        Path contexts = Path.of(args[2]);
        Path expected = Path.of(args[3]);
        byte[] export = provider ? EdcImport.boundedFile(Path.of(args[1]), 2097152) : null;
        byte[] data = provider ? EdcImport.boundedFile(Path.of(args[4]), 4096) : null;
        try (var identity = new ProofIdentity(provider);
             var http = new DspHttp(identity, provider ? SELLER : BUYER, contexts, EdcProof::capture)) {
            var proof = new EdcProof(provider, identity, http, data);
            if (provider) http.registerResource(proof.new FileEndpoint());
            var peer = proof.peer;
            http.serve(peer.context(), peer.negotiations(), peer.transfers(),
                    provider ? imported(export, contexts, expected) : null, export);
            return provider ? proof.sell() : proof.buy(contexts, expected, args[5]);
        }
    }

    @jakarta.ws.rs.Path("/data")
    public final class FileEndpoint {
        @GET
        public Response read(@HeaderParam("Authorization") String header, @HeaderParam("Agreement") String id) {
            if (header != null && header.startsWith("Bearer ")) {
                try {
                    var subject = identity.verify(header.substring(7), DATA);
                    if (peer.dataAllowed(id, subject)) return Response.ok(data, "application/octet-stream").build();
                    if (CONSUMER.equals(subject) && peer.agreementId().equals(id)
                            && (peer.ready("COMPLETING_REQUESTED") || peer.completed())) closedRead.countDown();
                } catch (SecurityException invalid) {
                    return Response.status(403).build();
                }
            }
            return Response.status(403).build();
        }
    }

    private static void save(String name, byte[] bytes) throws IOException {
        require(bytes.length > 0 && bytes.length <= 2097152);
        Files.write(WIRE.resolve(name + ".json"), bytes, StandardOpenOption.CREATE_NEW);
    }

    // Only the JSON entities of successful DSP exchanges, never headers or OAuth credentials.
    private static okhttp3.Response capture(Interceptor.Chain chain) throws IOException {
        var request = chain.request();
        String path = request.url().encodedPath();
        var response = chain.proceed(request);
        try {
            captureSuccess(request, path, response);
            return response;
        } catch (IOException | RuntimeException | Error failure) {
            response.close();
            throw failure;
        }
    }

    private static void captureSuccess(Request request, String path, okhttp3.Response response) throws IOException {
        if (response.isSuccessful() && path.startsWith("/2025-1/")) {
            var buffer = new Buffer();
            request.body().writeTo(buffer);
            var result = response.peekBody(2097153).bytes();
            String name = switch (path) {
                case "/2025-1/catalog/request" -> "catalog";
                case "/2025-1/negotiations/request" -> "negotiation";
                case "/2025-1/transfers/request" -> "transfer";
                default -> null;
            };
            if (name != null) {
                save(name + "-request", buffer.readByteArray());
                save(name.equals("catalog") ? name : name + "-ack", result);
            } else {
                var action = path.substring(path.lastIndexOf('/') + 1);
                save(action.equals("events") ? "finalization" : action, buffer.readByteArray());
                require(result.length == 0);
            }
        }
    }

    private byte[] encode(ProtocolRemoteMessage message) {
        return http.serializer.serialize(message).getBytes(UTF_8);
    }

    private byte[] exchange(URI uri, byte[] body, String token, String id, String label, int expected) throws Exception {
        var request = new Request.Builder().url(uri.toString());
        if (body != null) request.post(RequestBody.create(body, MediaType.get("application/json")));
        if (token != null) request.header("Authorization", "Bearer " + token);
        if (id != null) request.header("Agreement", id);
        try (var response = http.client.newCall(request.build()).execute()) {
            var bytes = response.peekBody(8193).bytes();
            require(response.code() == expected && bytes.length <= 8192);
            if (expected == 200) return bytes;
            if (body != null && expected != 413) {
                var error = JSON.readTree(bytes);
                var type = label.startsWith("/catalog/") ? "CatalogError" : "ContractNegotiationError";
                require(type.equals(error.path("@type").asText()) && error.path("code").asInt() == expected);
            } else {
                require(bytes.length == 0);
            }
            denied.add(label);
            return null;
        }
    }

    private String denials(String name, String audience, URI uri, byte[] body, String id,
                           int invalid, int unauthorized) throws Exception {
        var prefix = "/" + name + "/";
        exchange(uri, body, null, id, prefix + "missing", invalid);
        for (String fault : List.of("signature", "issuer", "audience", "participant", "expiry")) {
            exchange(uri, body, identity.invalidToken(fault, audience), id, prefix + fault, invalid);
        }
        exchange(uri, body, identity.token(OTHER, audience), id, prefix + "unauthorized", unauthorized);
        return identity.token(CONSUMER, audience);
    }

    private Map<String, Object> sell() throws Exception {
        identity.publish();
        await(peer::earlyRejected);
        require(peer.policyDenied());
        peer.agree();
        await(() -> peer.ready("VERIFIED"));
        require(peer.wrongParticipantRejected());
        peer.finalizeAgreement();
        await(() -> peer.ready("TRANSFER_INITIAL"));
        peer.start();
        await(() -> peer.ready("COMPLETING_REQUESTED"));
        peer.complete();
        require(closedRead.await(15, TimeUnit.SECONDS) && peer.finalized() && peer.completed());
        return Map.of("agreement", "FINALIZED", "state", "COMPLETED", "binding", peer.binding(),
                "agreementId", peer.agreementId());
    }

    private Map<String, Object> buy(Path contexts, Path expected, String digest) throws Exception {
        var message = CatalogRequestMessage.Builder.newInstance().protocol(DATASPACE_PROTOCOL_HTTP_V_2025_1)
                .counterPartyAddress(SELLER.toString()).counterPartyId(PROVIDER).build();
        var catalogUri = SELLER.resolve("/2025-1/catalog/request");
        var token = denials("catalog", "urn:example:catalog", catalogUri, encode(message), null, 401, 401);
        exchange(catalogUri, new byte[16385], token, null, "/catalog/oversized", 413);
        var input = http.dispatcher.dispatch(CONSUMER, byte[].class, message).get(10, TimeUnit.SECONDS).getContent();
        require(digest.equals(EdcImport.sha256(input)));
        var catalog = imported(input, contexts, expected);
        var initial = SELLER.resolve("/2025-1/negotiations/request");
        var buyer = denials("negotiations", PROVIDER, initial,
                encode(peer.probe(catalog, "urn:example:buoy-offer")), null, 404, 400);
        exchange(initial, encode(peer.probe(catalog, "urn:example:harbour-offer")), buyer, null,
                "/negotiations/unmapped-offer", 404);
        peer.request(catalog);
        exchange(initial, Files.readAllBytes(WIRE.resolve("negotiation-request.json")), buyer, null,
                "/negotiations/replay", 409);
        var early = peer.earlyVerification();
        var verify = SELLER.resolve("/2025-1/negotiations/" + early.getProviderPid() + "/agreement/verification");
        exchange(verify, encode(early), buyer, null, "/negotiations/out-of-order", 400);
        await(() -> peer.ready("AGREED"));
        exchange(verify, encode(peer.earlyVerification()), identity.token(OTHER, PROVIDER), null,
                "/negotiations/wrong-participant", 400);
        peer.verify();
        await(peer::finalized);

        String id = peer.agreementId();
        exchange(SELLER.resolve("/data"), null, identity.token(CONSUMER, DATA), id, "/data/before-transfer", 403);
        peer.requestTransfer();
        await(() -> peer.ready("STARTUP_REQUESTED"));
        URI endpoint = peer.pull();
        var reader = denials("data", DATA, endpoint, null, id, 403, 403);
        exchange(endpoint, null, reader, "urn:example:wrong", "/data/wrong-agreement", 403);
        var bytes = exchange(endpoint, null, reader, id, "/data/read", 200);
        require(bytes.length == 41 && REFERENCE.equals(EdcImport.sha256(bytes)));
        peer.complete();
        require(peer.finalized() && peer.completed());
        exchange(endpoint, null, reader, id, "/data/after-completion", 403);
        return Map.of("inputSha256", digest, "agreementId", id, "agreement", "FINALIZED", "state", "COMPLETED",
                "transfer", "HttpData-PULL", "bytes", bytes.length, "contentSha256", REFERENCE, "denied", denied);
    }
}
