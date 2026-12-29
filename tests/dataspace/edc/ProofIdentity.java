import com.nimbusds.jose.JOSEObjectType;
import com.nimbusds.jose.JWSAlgorithm;
import com.nimbusds.jose.JWSHeader;
import com.nimbusds.jose.crypto.RSASSASigner;
import com.nimbusds.jose.crypto.RSASSAVerifier;
import com.nimbusds.jose.util.JSONObjectUtils;
import com.nimbusds.jwt.JWTClaimsSet;
import com.nimbusds.jwt.SignedJWT;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpsConfigurator;
import com.sun.net.httpserver.HttpsServer;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.math.BigInteger;
import java.net.InetSocketAddress;
import java.net.Proxy;
import java.net.URI;
import java.net.URLDecoder;
import java.net.URLEncoder;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
import java.security.KeyFactory;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.KeyStore;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.security.cert.Certificate;
import java.security.interfaces.RSAPrivateKey;
import java.security.interfaces.RSAPublicKey;
import java.security.spec.X509EncodedKeySpec;
import java.time.Instant;
import java.util.Base64;
import java.util.Date;
import java.util.List;
import java.util.Map;
import java.util.Properties;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.ArrayBlockingQueue;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import javax.net.ssl.HttpsURLConnection;
import javax.net.ssl.KeyManagerFactory;
import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;
import org.bouncycastle.asn1.x500.X500Name;
import org.bouncycastle.asn1.x509.Extension;
import org.bouncycastle.asn1.x509.GeneralName;
import org.bouncycastle.asn1.x509.GeneralNames;
import org.bouncycastle.cert.jcajce.JcaX509CertificateConverter;
import org.bouncycastle.cert.jcajce.JcaX509v3CertificateBuilder;
import org.bouncycastle.operator.jcajce.JcaContentSignerBuilder;
import org.eclipse.edc.spi.iam.ClaimToken;
import org.eclipse.edc.spi.iam.IdentityService;
import org.eclipse.edc.spi.iam.TokenParameters;
import org.eclipse.edc.spi.iam.TokenRepresentation;
import org.eclipse.edc.spi.iam.VerificationContext;
import org.eclipse.edc.spi.result.Result;

import static java.nio.charset.StandardCharsets.US_ASCII;
import static java.nio.charset.StandardCharsets.UTF_8;

/** Disposable OAuth issuer and EDC identity adapter. Authorization belongs to the provider. */
public final class ProofIdentity implements IdentityService, AutoCloseable {
    private static final String PROVIDER = "provider";
    private static final String CONSUMER = "consumer";
    private static final Path BUNDLE = Path.of(System.getProperty("java.io.tmpdir"), "edc-consumer.bin");
    private static final String BEARER = "Bearer ";
    private static final List<String> FAULTS = List.of("signature", "issuer", "audience", "participant", "expiry");
    private static final String GRANT = "grant_type=client_credentials&resource=";
    private static final String FORM = "application/x-www-form-urlencoded";
    private static final String REJECTED = "Participant authentication failed";
    private static final long LIFETIME = 120;
    private static final Map<String, String> CLIENTS = Map.of(
            "consumer", "urn:example:consumer", "provider", "urn:example:provider", "other", "urn:example:other");
    private static final JOSEObjectType ACCESS_TOKEN = new JOSEObjectType("at+jwt");
    private final Map<String, String> credentials = new ConcurrentHashMap<>();
    private final ThreadPoolExecutor workers = new ThreadPoolExecutor(
            2, 2, 0, TimeUnit.SECONDS, new ArrayBlockingQueue<>(4));
    private final String keyId;
    private final Properties bundle = new Properties();
    private final X509TrustManager trustManager;
    private final KeyPair signing;
    private final KeyPair untrusted;
    private final SSLContext serverTls;
    private final SSLContext clientTls;
    private final HttpsServer server;
    private final String issuer = "https://" + PROVIDER + ":18445";
    private boolean published;
    private volatile boolean closed;

    public static URI providerBase() {
        return URI.create("https://" + PROVIDER + ":18443/");
    }

    public static URI consumerBase() {
        return URI.create("https://" + CONSUMER + ":18444/");
    }

    private static KeyStore tlsStore(String host, KeyPairGenerator generator, SecureRandom random) throws Exception {
        var tlsKey = generator.generateKeyPair();
        var subject = new X500Name("CN=" + host);
        var now = Instant.now();
        var cert = new JcaX509v3CertificateBuilder(subject, new BigInteger(128, random).add(BigInteger.ONE),
                Date.from(now.minusSeconds(60)), Date.from(now.plusSeconds(1800)), subject, tlsKey.getPublic());
        cert.addExtension(Extension.subjectAlternativeName, false,
                new GeneralNames(new GeneralName(GeneralName.dNSName, host)));
        var certificate = new JcaX509CertificateConverter().getCertificate(cert.build(
                new JcaContentSignerBuilder("SHA256withRSA").build(tlsKey.getPrivate())));
        var store = KeyStore.getInstance("PKCS12");
        store.load(null, null);
        store.setKeyEntry("server", tlsKey.getPrivate(), new char[0], new Certificate[] {certificate});
        return store;
    }

    /** The provider owns the OAuth issuer. Its signing key stays here. */
    public ProofIdentity(boolean provider) {
        HttpsServer pending = null;
        try {
            var random = new SecureRandom();
            KeyStore store;
            if (provider) {
                var generator = KeyPairGenerator.getInstance("RSA");
                generator.initialize(2048, random);
                signing = generator.generateKeyPair();
                untrusted = generator.generateKeyPair();
                keyId = UUID.randomUUID().toString();
                store = tlsStore(PROVIDER, generator, random);
                var peer = tlsStore(CONSUMER, generator, random);
                store.setCertificateEntry("peer", peer.getCertificate("server"));
                peer.setCertificateEntry("peer", store.getCertificate("server"));
                try (var encoded = new ByteArrayOutputStream()) {
                    peer.store(encoded, new char[0]);
                    bundle.setProperty("tls", Base64.getEncoder().encodeToString(encoded.toByteArray()));
                }
                bundle.setProperty("public", Base64.getEncoder().encodeToString(signing.getPublic().getEncoded()));
                bundle.setProperty("kid", keyId);
                for (String id : CLIENTS.keySet()) {
                    var secret = new byte[32];
                    random.nextBytes(secret);
                    var pair = id + ":" + Base64.getUrlEncoder().withoutPadding().encodeToString(secret);
                    credentials.put(id, "Basic " + Base64.getEncoder().encodeToString(pair.getBytes(US_ASCII)));
                    if (!"provider".equals(id)) {
                        bundle.setProperty(id, credentials.get(id));
                    }
                }
            } else {
                byte[] input = System.in.readNBytes(65537);
                require(input.length <= 65536);
                bundle.load(new ByteArrayInputStream(input));
                var decoder = Base64.getDecoder();
                var key = new X509EncodedKeySpec(decoder.decode(bundle.getProperty("public")));
                signing = new KeyPair(KeyFactory.getInstance("RSA").generatePublic(key), null);
                untrusted = null;
                keyId = bundle.getProperty("kid");
                store = KeyStore.getInstance("PKCS12");
                store.load(new ByteArrayInputStream(decoder.decode(bundle.getProperty("tls"))), new char[0]);
                credentials.put("consumer", bundle.getProperty("consumer"));
                credentials.put("other", bundle.getProperty("other"));
            }
            var keys = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm());
            keys.init(store, new char[0]);
            serverTls = SSLContext.getInstance("TLSv1.3");
            serverTls.init(keys.getKeyManagers(), null, random);
            var trust = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());
            trust.init(store);
            trustManager = (X509TrustManager) trust.getTrustManagers()[0];
            clientTls = SSLContext.getInstance("TLSv1.3");
            clientTls.init(null, trust.getTrustManagers(), random);

            if (provider) {
                pending = HttpsServer.create(new InetSocketAddress(PROVIDER, 18445), 4);
                pending.setHttpsConfigurator(new HttpsConfigurator(serverTls));
                pending.setExecutor(workers);
                pending.createContext("/token", this::grant);
                pending.start();
            }
            server = pending;
        } catch (Exception failure) {
            if (pending != null) {
                pending.stop(0);
            }
            workers.shutdownNow();
            throw new IllegalStateException("Could not start disposable identity adapter");
        }
    }

    /** Publish the consumer's bootstrap material only after the provider's DSP endpoint is ready. */
    public synchronized void publish() throws IOException {
        require(!closed && server != null && !published && Files.notExists(BUNDLE));
        for (String audience : List.of("urn:example:catalog", "urn:example:provider", "urn:example:data")) {
            for (String reason : FAULTS) {
                bundle.setProperty(audience + "/" + reason, issue("consumer", audience, reason));
            }
        }
        var pending = Files.createTempFile("consumer", ".tmp");
        try {
            try (var stream = Files.newOutputStream(pending)) {
                bundle.store(stream, null);
            }
            Files.move(pending, BUNDLE, StandardCopyOption.ATOMIC_MOVE);
            published = true;
            bundle.clear();
        } finally {
            Files.deleteIfExists(pending);
        }
    }

    public X509TrustManager trustManager() {
        return trustManager;
    }

    public SSLContext serverContext() {
        return serverTls;
    }

    public SSLContext clientContext() {
        return clientTls;
    }

    private static void require(boolean accepted) {
        if (!accepted) {
            throw new SecurityException(REJECTED);
        }
    }

    private static boolean resource(String audience) {
        return audience != null && audience.matches("urn:example:[a-zA-Z0-9.:-]{1,96}");
    }

    private static void reply(HttpExchange exchange, int status, Map<String, Object> response) throws IOException {
        byte[] body = JSONObjectUtils.toJSONString(response).getBytes(UTF_8);
        var headers = exchange.getResponseHeaders();
        headers.set("Content-Type", "application/json");
        headers.set("Cache-Control", "no-store");
        headers.set("Pragma", "no-cache");
        exchange.sendResponseHeaders(status, body.length);
        exchange.getResponseBody().write(body);
    }

    /** Only client authentication selects the subject. No caller-supplied identity claim is accepted. */
    private void grant(HttpExchange exchange) throws IOException {
        try (exchange) {
            var headers = exchange.getRequestHeaders();
            var auth = headers.get("Authorization");
            String client = null;
            if (auth != null && auth.size() == 1 && auth.get(0).length() <= 128) {
                for (var entry : credentials.entrySet()) {
                    if (MessageDigest.isEqual(entry.getValue().getBytes(US_ASCII), auth.get(0).getBytes(US_ASCII))) {
                        client = entry.getKey();
                    }
                }
            }
            if (client == null) {
                exchange.getResponseHeaders().set("WWW-Authenticate", "Basic");
                reply(exchange, 401, Map.of("error", "invalid_client"));
                return;
            }
            String audience;
            try {
                require("POST".equals(exchange.getRequestMethod()) && "/token".equals(exchange.getRequestURI().toString()));
                require(FORM.equals(headers.getFirst("Content-Type")));
                byte[] raw = exchange.getRequestBody().readNBytes(513);
                require(raw.length <= 512);
                var form = new String(raw, US_ASCII);
                require(form.startsWith(GRANT));
                audience = URLDecoder.decode(form.substring(GRANT.length()), UTF_8);
                require(resource(audience));
            } catch (IllegalArgumentException | SecurityException invalid) {
                reply(exchange, 400, Map.of("error", "invalid_request"));
                return;
            }
            reply(exchange, 200, Map.of("access_token", issue(client, audience, ""),
                    "token_type", "Bearer", "expires_in", LIFETIME));
        }
    }

    public String token(String issuerParticipant, String audience) {
        require(!closed && resource(audience));
        var client = CLIENTS.entrySet().stream().filter(e -> e.getValue().equals(issuerParticipant))
                .findFirst().orElseThrow(() -> new SecurityException(REJECTED)).getKey();
        require((server != null) == "provider".equals(client));
        HttpsURLConnection connection = null;
        try {
            connection = (HttpsURLConnection) URI.create(issuer + "/token").toURL().openConnection(Proxy.NO_PROXY);
            connection.setSSLSocketFactory(clientTls.getSocketFactory());
            connection.setInstanceFollowRedirects(false);
            connection.setConnectTimeout(3000);
            connection.setReadTimeout(5000);
            connection.setRequestMethod("POST");
            connection.setDoOutput(true);
            connection.setRequestProperty("Authorization", credentials.get(client));
            connection.setRequestProperty("Content-Type", FORM);
            var request = (GRANT + URLEncoder.encode(audience, UTF_8)).getBytes(US_ASCII);
            connection.setFixedLengthStreamingMode(request.length);
            try (var output = connection.getOutputStream()) {
                output.write(request);
            }
            require(connection.getResponseCode() == 200);
            try (var input = connection.getInputStream()) {
                var bytes = input.readNBytes(8193);
                require(bytes.length <= 8192);
                var response = JSONObjectUtils.parse(new String(bytes, UTF_8));
                require("Bearer".equals(response.get("token_type")));
                var jwt = (String) response.get("access_token");
                require(issuerParticipant.equals(verify(jwt, audience)));
                return jwt;
            }
        } catch (Exception failure) {
            throw new SecurityException(REJECTED);
        } finally {
            if (connection != null) {
                connection.disconnect();
            }
        }
    }

    /** Local denial controls. Each token differs in one trust or binding requirement. */
    public String invalidToken(String reason, String audience) {
        require(!closed && resource(audience));
        require(reason != null && FAULTS.contains(reason));
        String jwt = bundle.getProperty(audience + "/" + reason);
        require(jwt != null);
        // Slow setup must not turn a different negative case into a second expiry test.
        try {
            var expires = SignedJWT.parse(jwt).getJWTClaimsSet().getExpirationTime().toInstant();
            require("expiry".equals(reason) ? expires.isBefore(Instant.now()) : expires.isAfter(Instant.now().plusSeconds(5)));
        } catch (java.text.ParseException invalid) {
            throw new SecurityException(REJECTED);
        }
        return jwt;
    }

    private String issue(String client, String audience, String fault) {
        var issued = Instant.now().minusSeconds("expiry".equals(fault) ? LIFETIME + 5 : 0);
        var claims = new JWTClaimsSet.Builder()
                .issuer("issuer".equals(fault) ? issuer + "/other" : issuer)
                .audience("audience".equals(fault) ? "urn:untrusted:recipient" : audience)
                .subject(CLIENTS.get(client))
                .claim("client_id", "participant".equals(fault) ? "other" : client)
                .issueTime(Date.from(issued)).expirationTime(Date.from(issued.plusSeconds(LIFETIME)))
                .jwtID(UUID.randomUUID().toString()).build();
        var header = new JWSHeader.Builder(JWSAlgorithm.RS256).type(ACCESS_TOKEN).keyID(keyId).build();
        var jwt = new SignedJWT(header, claims);
        try {
            var key = "signature".equals(fault) ? untrusted : signing;
            jwt.sign(new RSASSASigner((RSAPrivateKey) key.getPrivate()));
            return jwt.serialize();
        } catch (Exception failure) {
            throw new SecurityException(REJECTED);
        }
    }

    private ClaimToken authenticate(String token, String audience) {
        require(!closed && resource(audience) && token != null && !token.isEmpty() && token.length() <= 4096);
        try {
            var jwt = SignedJWT.parse(token);
            var header = jwt.getHeader();
            require(JWSAlgorithm.RS256.equals(header.getAlgorithm()) && ACCESS_TOKEN.equals(header.getType()));
            require(keyId.equals(header.getKeyID()) && Set.of("typ", "alg", "kid").equals(header.getIncludedParams()));
            require(jwt.verify(new RSASSAVerifier((RSAPublicKey) signing.getPublic())));
            var claims = jwt.getJWTClaimsSet();
            require(issuer.equals(claims.getIssuer()) && List.of(audience).equals(claims.getAudience()));
            var now = Instant.now();
            var issued = claims.getIssueTime().toInstant();
            var expires = claims.getExpirationTime().toInstant();
            require(!issued.isAfter(now) && now.isBefore(expires) && expires.equals(issued.plusSeconds(LIFETIME)));
            require(claims.getJWTID() != null && !claims.getJWTID().isBlank());
            var participant = CLIENTS.get(claims.getStringClaim("client_id"));
            require(participant != null && participant.equals(claims.getSubject()));
            return ClaimToken.Builder.newInstance().claims(claims.getClaims()).headers(header.toJSONObject()).build();
        } catch (Exception failure) {
            throw new SecurityException(REJECTED);
        }
    }

    public String verify(String token, String audience) {
        return authenticate(token, audience).getStringClaim("sub");
    }

    @Override
    public Result<TokenRepresentation> obtainClientCredentials(String participantContextId, TokenParameters parameters) {
        try {
            require(parameters.getHeaders().isEmpty() && parameters.getClaims().keySet().equals(Set.of("aud")));
            var jwt = token(participantContextId, parameters.getStringClaim("aud"));
            return Result.success(TokenRepresentation.Builder.newInstance().token(BEARER + jwt).expiresIn(LIFETIME).build());
        } catch (RuntimeException rejected) {
            return Result.failure(REJECTED);
        }
    }

    @Override
    public Result<ClaimToken> verifyJwtToken(String participantContextId, TokenRepresentation token,
                                            VerificationContext context) {
        try {
            String value = token.getToken();
            require(value.startsWith(BEARER));
            return Result.success(authenticate(value.substring(BEARER.length()), participantContextId));
        } catch (RuntimeException rejected) {
            return Result.failure(REJECTED);
        }
    }

    @Override
    public synchronized void close() {
        if (closed) {
            return;
        }
        closed = true;
        if (server != null) {
            server.stop(0);
        }
        bundle.clear();
        workers.shutdownNow();
        credentials.clear();
        try {
            workers.awaitTermination(2, TimeUnit.SECONDS);
        } catch (InterruptedException interrupted) {
            Thread.currentThread().interrupt();
        }
        if (published) {
            try {
                Files.deleteIfExists(BUNDLE);
            } catch (IOException failure) {
                throw new IllegalStateException("Could not remove consumer bootstrap material");
            }
        }
    }
}
