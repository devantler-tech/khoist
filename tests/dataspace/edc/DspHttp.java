import com.sun.net.httpserver.HttpServer;
import dev.failsafe.RetryPolicy;
import jakarta.json.Json;
import jakarta.json.JsonObject;
import jakarta.ws.rs.container.ContainerRequestFilter;
import jakarta.ws.rs.container.ContainerResponseFilter;
import jakarta.ws.rs.core.MediaType;
import jakarta.ws.rs.core.MultivaluedMap;
import jakarta.ws.rs.ext.MessageBodyWriter;
import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.lang.annotation.Annotation;
import java.lang.reflect.Type;
import java.net.Proxy;
import java.net.URI;
import java.nio.file.Path;
import java.util.List;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.stream.Collectors;
import okhttp3.OkHttpClient;
import okhttp3.Response;
import org.eclipse.edc.boot.system.DefaultServiceExtensionContext;
import org.eclipse.edc.boot.system.injection.InjectionContainer;
import org.eclipse.edc.boot.system.injection.InjectionPointDefaultServiceSupplier;
import org.eclipse.edc.boot.system.injection.InjectionPointScanner;
import org.eclipse.edc.boot.system.injection.InjectorImpl;
import org.eclipse.edc.connector.controlplane.catalog.DataServiceRegistryImpl;
import org.eclipse.edc.connector.controlplane.catalog.spi.Catalog;
import org.eclipse.edc.connector.controlplane.catalog.spi.CatalogRequestMessage;
import org.eclipse.edc.connector.controlplane.catalog.spi.DataServiceRegistry;
import org.eclipse.edc.connector.controlplane.catalog.spi.Dataset;
import org.eclipse.edc.connector.controlplane.catalog.spi.DatasetRequestMessage;
import org.eclipse.edc.connector.controlplane.services.spi.catalog.CatalogProtocolService;
import org.eclipse.edc.connector.controlplane.services.spi.contractnegotiation.ContractNegotiationProtocolService;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.ProtocolRemoteMessageDispatcher;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.RequestBasePathProvider;
import org.eclipse.edc.connector.controlplane.services.spi.transferprocess.TransferProcessProtocolService;
import org.eclipse.edc.connector.core.profile.DataspaceProfileContextRegistryImpl;
import org.eclipse.edc.controlplane.iam.AudienceResolver;
import org.eclipse.edc.http.client.EdcHttpClientImpl;
import org.eclipse.edc.http.spi.EdcHttpClient;
import org.eclipse.edc.json.JacksonTypeManager;
import org.eclipse.edc.json.JsonMapperFactory;
import org.eclipse.edc.jsonld.JsonLdConfiguration;
import org.eclipse.edc.jsonld.TitaniumJsonLd;
import org.eclipse.edc.jsonld.spi.JsonLd;
import org.eclipse.edc.participant.spi.NoOpParticipantIdMapper;
import org.eclipse.edc.participant.spi.ParticipantIdMapper;
import org.eclipse.edc.participantcontext.single.spi.SingleParticipantContextSupplier;
import org.eclipse.edc.participantcontext.spi.types.ParticipantContext;
import org.eclipse.edc.policy.context.request.RequestScopeExtractorRegistryImpl;
import org.eclipse.edc.policy.context.request.spi.RequestScopeExtractorRegistry;
import org.eclipse.edc.protocol.dsp.catalog.http.api.v2025.DspCatalogApi2025Extension;
import org.eclipse.edc.protocol.dsp.catalog.http.dispatcher.DspCatalogHttpDispatcherExtension;
import org.eclipse.edc.protocol.dsp.catalog.transform.v2025.DspCatalogTransformV2025Extension;
import org.eclipse.edc.protocol.dsp.http.DspHttpCoreExtension;
import org.eclipse.edc.protocol.dsp.http.api.configuration.v2025.DspApiConfigurationV2025Extension;
import org.eclipse.edc.protocol.dsp.http.spi.api.DspBaseWebhookAddress;
import org.eclipse.edc.protocol.dsp.http.spi.message.DspRequestHandler;
import org.eclipse.edc.protocol.dsp.http.spi.serialization.JsonLdRemoteMessageSerializer;
import org.eclipse.edc.protocol.dsp.negotiation.http.api.v2025.DspNegotiationApi2025Extension;
import org.eclipse.edc.protocol.dsp.negotiation.http.dispatcher.DspNegotiationHttpDispatcherExtension;
import org.eclipse.edc.protocol.dsp.negotiation.transform.v2025.DspNegotiationTransformV2025Extension;
import org.eclipse.edc.protocol.dsp.spi.transform.DspProtocolTypeTransformerRegistry;
import org.eclipse.edc.protocol.dsp.transferprocess.http.api.v2025.DspTransferProcessApi2025Extension;
import org.eclipse.edc.protocol.dsp.transferprocess.http.dispatcher.DspTransferProcessDispatcherExtension;
import org.eclipse.edc.protocol.dsp.transferprocess.transform.v2025.DspTransferProcessTransformV2025Extension;
import org.eclipse.edc.protocol.spi.DataspaceProfileContextRegistry;
import org.eclipse.edc.protocol.spi.DefaultParticipantIdExtractionFunction;
import org.eclipse.edc.protocol.spi.ProtocolWebhookResolver;
import org.eclipse.edc.query.CriterionOperatorRegistryImpl;
import org.eclipse.edc.runtime.core.validator.JsonObjectValidatorRegistryImpl;
import org.eclipse.edc.spi.iam.TokenRepresentation;
import org.eclipse.edc.spi.monitor.Monitor;
import org.eclipse.edc.spi.query.CriterionOperatorRegistry;
import org.eclipse.edc.spi.result.Result;
import org.eclipse.edc.spi.result.ServiceResult;
import org.eclipse.edc.spi.system.ServiceExtension;
import org.eclipse.edc.spi.system.configuration.ConfigFactory;
import org.eclipse.edc.spi.types.TypeManager;
import org.eclipse.edc.token.spi.TokenDecorator;
import org.eclipse.edc.transform.TypeTransformerRegistryImpl;
import org.eclipse.edc.transform.spi.TypeTransformerRegistry;
import org.eclipse.edc.validator.spi.JsonObjectValidatorRegistry;
import org.eclipse.edc.web.jersey.providers.jsonld.JsonObjectMessageBodyReader;
import org.eclipse.edc.web.spi.WebService;
import org.glassfish.jersey.jdkhttp.JdkHttpServerFactory;
import org.glassfish.jersey.server.ResourceConfig;

import static java.nio.charset.StandardCharsets.UTF_8;
import static org.eclipse.edc.jsonld.spi.Namespaces.DSPACE_CONTEXT_2025_1;
import static org.eclipse.edc.jsonld.spi.Namespaces.EDC_DSPACE_CONTEXT;
import static org.eclipse.edc.spi.constants.CoreConstants.JSON_LD;

/** Runs only the released DSP extensions used by this participant. */
final class DspHttp implements WebService, AutoCloseable {
    private final Monitor monitor = new Monitor() {};
    private final DefaultServiceExtensionContext context = new DefaultServiceExtensionContext(monitor, ConfigFactory.empty());
    private final ResourceConfig web = new ResourceConfig();
    private final java.util.concurrent.ExecutorService workers = Executors.newFixedThreadPool(3);
    private final URI base;
    private final ProofIdentity identity;
    private HttpServer server;
    private boolean interceptorRegistered;
    final OkHttpClient client;
    final ProtocolRemoteMessageDispatcher dispatcher;
    final JsonLdRemoteMessageSerializer serializer;

    DspHttp(ProofIdentity identity, URI base, Path contexts, okhttp3.Interceptor capture) throws Exception {
        this.base = base;
        this.identity = identity;
        context.initialize();
        var types = new JacksonTypeManager();
        types.registerContext(JSON_LD, JsonMapperFactory.defaultJsonMapper());
        var jsonLd = new TitaniumJsonLd(monitor, JsonLdConfiguration.Builder.newInstance()
                .httpEnabled(false).httpsEnabled(false).build());
        jsonLd.registerCachedDocument(DSPACE_CONTEXT_2025_1, contexts.resolve("context.jsonld").toUri());
        jsonLd.registerCachedDocument("https://w3id.org/dspace/2025/1/odrl-profile.jsonld",
                contexts.resolve("odrl-profile.jsonld").toUri());
        try (var input = DspHttp.class.getResourceAsStream("/document/dspace-edc-context-v1.jsonld");
             var reader = Json.createReader(input)) {
            jsonLd.registerCachedDocument(EDC_DSPACE_CONTEXT, reader.readObject());
        }
        var validators = new JsonObjectValidatorRegistryImpl();
        context.registerService(JsonObjectValidatorRegistry.class, validators);
        context.registerService(TypeManager.class, types);
        context.registerService(JsonLd.class, jsonLd);
        context.registerService(TypeTransformerRegistry.class, new TypeTransformerRegistryImpl(monitor));
        context.registerService(CriterionOperatorRegistry.class, CriterionOperatorRegistryImpl.ofDefaults());
        context.registerService(ParticipantIdMapper.class, new NoOpParticipantIdMapper());
        context.registerService(DataspaceProfileContextRegistry.class, new DataspaceProfileContextRegistryImpl());
        context.registerService(DefaultParticipantIdExtractionFunction.class, claims -> claims.getStringClaim("sub"));
        context.registerService(DspBaseWebhookAddress.class, () -> base.resolve("/").toString().replaceFirst("/$", ""));
        context.registerService(ProtocolWebhookResolver.class, (participant, protocol) -> base::toString);
        context.registerService(org.eclipse.edc.spi.iam.IdentityService.class, identity);
        context.registerService(TokenDecorator.class, builder -> builder);
        context.registerService(RequestScopeExtractorRegistry.class, new RequestScopeExtractorRegistryImpl());
        context.registerService(AudienceResolver.class, msg -> Result.success(
                msg instanceof CatalogRequestMessage ? "urn:example:catalog" : msg.getCounterPartyId()));
        client = new OkHttpClient.Builder().proxy(Proxy.NO_PROXY)
                .sslSocketFactory(identity.clientContext().getSocketFactory(), identity.trustManager())
                .followRedirects(false).followSslRedirects(false).retryOnConnectionFailure(false)
                .callTimeout(8, TimeUnit.SECONDS).addInterceptor(capture).build();
        var retry = RetryPolicy.<Response>builder().withMaxRetries(0).build();
        context.registerService(RetryPolicy.class, retry);
        context.registerService(EdcHttpClient.class, new EdcHttpClientImpl(client, retry, monitor));
        install(new DspApiConfigurationV2025Extension());
        install(new DspCatalogTransformV2025Extension());
        install(new DspNegotiationTransformV2025Extension());
        install(new DspTransferProcessTransformV2025Extension());
        var http = install(new DspHttpCoreExtension());
        dispatcher = http.dspHttpRemoteMessageDispatcher(context);
        serializer = http.jsonLdRemoteMessageSerializer();
        context.registerService(ProtocolRemoteMessageDispatcher.class, dispatcher);
        context.registerService(JsonLdRemoteMessageSerializer.class, serializer);
        context.registerService(DspProtocolTypeTransformerRegistry.class, http.dspTransformerRegistry());
        context.registerService(RequestBasePathProvider.class, http.dspRequestBasePathProvider());
        context.registerService(DspRequestHandler.class, http.dspRequestHandler());
        install(new DspCatalogHttpDispatcherExtension());
        install(new DspNegotiationHttpDispatcherExtension());
        install(new DspTransferProcessDispatcherExtension());
        context.registerService(WebService.class, this);
        web.register(new JsonObjectMessageBodyReader(jsonLd, types, JSON_LD, validators));
        web.register(new JsonWriter());
        web.register((ContainerRequestFilter) request -> {
            var bytes = request.getEntityStream().readNBytes(16385);
            if (bytes.length > 16384) {
                request.abortWith(jakarta.ws.rs.core.Response.status(413).build());
            } else {
                request.setEntityStream(new ByteArrayInputStream(bytes));
            }
        });
    }

    private <T extends ServiceExtension> T install(T extension) {
        var points = new InjectionPointScanner().getInjectionPoints(extension).collect(Collectors.toSet());
        var container = new InjectionContainer<>(extension, points, List.of());
        new InjectorImpl(new InjectionPointDefaultServiceSupplier()).inject(container, context);
        extension.initialize(context);
        return extension;
    }

    void serve(ParticipantContext participant, ContractNegotiationProtocolService negotiations,
               TransferProcessProtocolService transfers, Catalog catalog, byte[] exported) {
        context.registerService(SingleParticipantContextSupplier.class, () -> ServiceResult.success(participant));
        if (catalog != null) {
            context.registerService(DataServiceRegistry.class, new DataServiceRegistryImpl());
            context.registerService(CatalogProtocolService.class, new CatalogProtocolService() {
                @Override
                public ServiceResult<Catalog> getCatalog(ParticipantContext owner, CatalogRequestMessage request,
                                                         TokenRepresentation token) {
                    var auth = token.getToken();
                    try {
                        if (auth != null && auth.startsWith("Bearer ") && "urn:example:consumer".equals(
                                identity.verify(auth.substring(7), "urn:example:catalog"))) {
                            return ServiceResult.success(catalog);
                        }
                    } catch (SecurityException invalid) {
                        return ServiceResult.unauthorized("Invalid credentials");
                    }
                    return ServiceResult.unauthorized("Not authorized");
                }
                @Override
                public ServiceResult<Dataset> getDataset(ParticipantContext owner, DatasetRequestMessage request,
                                                         TokenRepresentation token) {
                    return ServiceResult.notFound("Unsupported request");
                }
            });
            install(new DspCatalogApi2025Extension());
            // Preserve distribution identity after EDC accepts and transforms the catalogue.
            web.register((ContainerResponseFilter) (request, response) -> {
                if (response.getStatus() == 200 && response.getEntity() instanceof JsonObject
                        && request.getUriInfo().getRequestUri().getPath().equals("/2025-1/catalog/request")) {
                    response.setEntity(exported, new Annotation[0], MediaType.APPLICATION_JSON_TYPE);
                }
            });
        }
        context.registerService(ContractNegotiationProtocolService.class, negotiations);
        context.registerService(TransferProcessProtocolService.class, transfers);
        install(new DspNegotiationApi2025Extension());
        install(new DspTransferProcessApi2025Extension());
        context.freeze();
        server = JdkHttpServerFactory.createHttpServer(base.resolve("/"), web, identity.serverContext(), false);
        server.setExecutor(workers);
        server.start();
    }

    @Override public void registerResource(Object resource) { web.register(resource); }
    @Override public void registerResource(String alias, Object resource) { web.register(resource); }
    @Override public void registerDynamicResource(String alias, Class<?> type, Object resource) {
        // All three 2025-1 endpoints install the same writer interceptor.
        if (!interceptorRegistered) {
            web.register(resource);
            interceptorRegistered = true;
        }
    }

    public static final class JsonWriter implements MessageBodyWriter<JsonObject> {
        @Override public boolean isWriteable(Class<?> type, Type generic, Annotation[] annotations, MediaType media) {
            return JsonObject.class.isAssignableFrom(type);
        }
        @Override public void writeTo(JsonObject value, Class<?> type, Type generic, Annotation[] annotations,
                                     MediaType media, MultivaluedMap<String, Object> headers, OutputStream output) throws IOException {
            // Jersey owns the response stream. It must remain open until the response is committed.
            output.write(value.toString().getBytes(UTF_8));
        }
    }

    @Override public void close() {
        if (server != null) server.stop(1);
        workers.shutdownNow();
        client.dispatcher().executorService().shutdownNow();
        client.connectionPool().evictAll();
    }
}
