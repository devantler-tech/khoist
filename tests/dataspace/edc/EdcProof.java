import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpsConfigurator;
import com.sun.net.httpserver.HttpsServer;
import java.io.IOException;
import java.io.OutputStream;
import java.io.PrintStream;
import java.net.InetSocketAddress;
import java.net.Proxy;
import java.net.URI;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import javax.net.ssl.HttpsURLConnection;

/** Isolated provider endpoints and consumer checks. Only the public receipt leaves this JVM. */
public final class EdcProof {
    private static final String CONSUMER = "urn:example:consumer";
    private static final String OFFER = "urn:example:buoy-offer";
    private static final String REFERENCE = "53c2eeed8674c0adec4cbdb6014e862999822f57ce6ffb7e7f66d7cebb7e78e8";
    private static final int LIMIT = 2 * 1024 * 1024;
    private final ProofIdentity identity;
    private final URI base;
    private final Negotiation negotiation;
    private final Transfer transfer;
    private final List<String> denied = new ArrayList<>();

    private EdcProof(ProofIdentity identity, HttpsServer server, byte[] catalog, byte[] data) {
        this.identity = identity;
        base = URI.create("https://127.0.0.1:" + server.getAddress().getPort() + "/");
        negotiation = new Negotiation(identity, base, (token, body) -> {
            try {
                return request(base.resolve("/negotiations"), token, null, null, body);
            } catch (IOException e) {
                throw new IllegalStateException("Initial request failed");
            }
        });
        transfer = new Transfer(negotiation, identity, base);
        server.setHttpsConfigurator(new HttpsConfigurator(identity.serverContext()));
        server.createContext("/catalog", e -> serve(e, "/catalog", catalog));
        server.createContext("/negotiations", e -> serve(e, "/negotiations", null));
        server.createContext("/data", e -> serve(e, "/data", data));
    }

    private static void require(boolean valid) {
        if (!valid) {
            throw new IllegalStateException("Reference transfer check failed");
        }
    }

    private static String audience(String path) {
        return switch (path) {
            case "/catalog" -> "urn:example:catalog";
            case "/negotiations" -> "urn:example:provider";
            case "/data" -> "urn:example:data";
            default -> throw new IllegalArgumentException();
        };
    }

    private boolean authorized(String token, String path, String agreement) {
        String id;
        try {
            id = identity.verify(token, audience(path));
        } catch (SecurityException e) {
            return false;
        }
        return path.equals("/catalog") ? CONSUMER.equals(id) : transfer.ready(id, agreement);
    }

    private void serve(HttpExchange exchange, String path, byte[] bytes) throws IOException {
        try (exchange) {
            String method = path.equals("/negotiations") ? "POST" : "GET";
            var body = exchange.getRequestBody().readNBytes(16385);
            if (!path.equals(exchange.getRequestURI().toString()) || !method.equals(exchange.getRequestMethod())
                    || body.length > 16384 || (method.equals("GET") && body.length != 0)) {
                exchange.sendResponseHeaders(400, -1);
                return;
            }
            var headers = exchange.getRequestHeaders();
            var auth = headers.getFirst("Authorization");
            String token = auth != null && auth.startsWith("Bearer ") ? auth.substring(7) : "";
            if (path.equals("/negotiations")) {
                bytes = negotiation.receive(token, body);
            } else if (!authorized(token, path, headers.getFirst("Agreement"))) {
                bytes = null;
            }
            if (bytes == null) {
                exchange.sendResponseHeaders(403, -1);
            } else {
                exchange.sendResponseHeaders(200, bytes.length);
                exchange.getResponseBody().write(bytes);
            }
        }
    }

    private byte[] request(URI endpoint, String token, String binding, String negative) throws IOException {
        var body = endpoint.getPath().equals("/negotiations") ? negotiation.probe(binding) : null;
        return request(endpoint, token, binding, negative, body);
    }

    private byte[] request(URI endpoint, String token, String binding, String negative, byte[] body) throws IOException {
        String path = endpoint.getPath();
        require(base.resolve(path).equals(endpoint));
        var connection = (HttpsURLConnection) endpoint.toURL().openConnection(Proxy.NO_PROXY);
        try {
            connection.setSSLSocketFactory(identity.clientContext().getSocketFactory());
            connection.setInstanceFollowRedirects(false);
            connection.setReadTimeout(5000);
            connection.setConnectTimeout(5000);
            if (token != null) {
                connection.setRequestProperty("Authorization", "Bearer " + token);
            }
            if (body != null) {
                require(body.length > 0 && body.length <= 16384);
                connection.setRequestMethod("POST");
                connection.setDoOutput(true);
                connection.setFixedLengthStreamingMode(body.length);
                try (var stream = connection.getOutputStream()) {
                    stream.write(body);
                }
            } else if (path.equals("/data")) {
                connection.setRequestProperty("Agreement", binding);
            }
            int status = connection.getResponseCode();
            if (negative != null) {
                require(status == 403 && connection.getContentLengthLong() == 0);
                if (body != null) {
                    negotiation.checkDenial(negative);
                }
                denied.add(path + "/" + negative);
                return new byte[0];
            }
            require(status == 200);
            try (var input = connection.getInputStream()) {
                var bytes = input.readNBytes(LIMIT + 1);
                require(bytes.length <= LIMIT);
                return bytes;
            }
        } finally {
            connection.disconnect();
        }
    }

    private String checkedToken(URI uri, String binding) throws IOException {
        var aud = audience(uri.getPath());
        request(uri, null, binding, "missing");
        for (String fault : List.of("signature", "issuer", "audience", "participant", "expiry")) {
            request(uri, identity.invalidToken(fault, aud), binding, fault);
        }
        request(uri, identity.token("urn:example:other", aud), binding, "unauthorized");
        return identity.token(CONSUMER, aud);
    }

    private Map<String, Object> run(Path contexts, Path expected, String digest) throws Exception {
        var catalogUri = base.resolve("/catalog");
        var received = request(catalogUri, checkedToken(catalogUri, null), null, null);
        require(digest.equals(EdcImport.sha256(received)));
        var catalog = EdcImport.verify(received, contexts, expected, new PrintStream(OutputStream.nullOutputStream()));
        var agreement = negotiation.negotiate(catalog);
        var id = agreement.getAgreementId();
        require(negotiation.finalized(id) && OFFER.equals(negotiation.approvedOfferId()));
        var service = base.resolve("/negotiations");
        String buyer = checkedToken(service, OFFER);
        request(service, buyer, "urn:example:harbour-offer", "unmapped-offer");

        var data = base.resolve("/data");
        request(data, identity.token(CONSUMER, audience("/data")), id, "before-transfer");
        var endpoint = transfer.start(agreement, catalog);
        String reader = checkedToken(endpoint, id);
        request(endpoint, reader, "unrelated", "wrong-agreement");
        var bytes = request(endpoint, reader, id, null);
        String content = EdcImport.sha256(bytes);
        require(REFERENCE.equals(content));
        transfer.complete(id);
        request(endpoint, reader, id, "after-completion");
        return Map.of("inputSha256", digest, "binding", negotiation.binding(),
                "agreement", "FINALIZED", "transfer", "HttpData-PULL", "state", "COMPLETED", "bytes", bytes.length,
                "contentSha256", content, "denied", denied);
    }

    public static void main(String[] args) {
        var output = System.out;
        System.setOut(new PrintStream(OutputStream.nullOutputStream()));
        try {
            String receipt;
            try (var identity = new ProofIdentity()) {
                var server = HttpsServer.create(new InetSocketAddress("127.0.0.1", 0), 4);
                try {
                    var proof = new EdcProof(identity, server, EdcImport.boundedFile(Path.of(args[0]), LIMIT),
                            EdcImport.boundedFile(Path.of(args[3]), 4096));
                    server.start();
                    var result = proof.run(Path.of(args[1]), Path.of(args[2]), args[4]);
                    receipt = new ObjectMapper().writeValueAsString(result);
                } finally {
                    server.stop(0);
                }
            }
            output.println(receipt);
            require(!output.checkError());
        } catch (Exception failure) {
            System.err.println("EDC reference transfer rejected: " + failure.getClass().getSimpleName());
            System.exit(1);
        }
    }
}
