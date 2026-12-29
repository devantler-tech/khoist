import org.eclipse.edc.connector.controlplane.asset.spi.domain.Asset;
import org.eclipse.edc.connector.controlplane.asset.spi.domain.DataplaneMetadata;
import org.eclipse.edc.connector.controlplane.asset.spi.index.AssetIndex;
import org.eclipse.edc.connector.controlplane.catalog.spi.Catalog;
import org.eclipse.edc.connector.controlplane.catalog.spi.policy.CatalogPolicyContext;
import org.eclipse.edc.connector.controlplane.contract.negotiation.ContractNegotiationApprovalGuard;
import org.eclipse.edc.connector.controlplane.contract.negotiation.NegotiationProcessorsImpl;
import org.eclipse.edc.connector.controlplane.contract.negotiation.command.handlers.InitiateNegotiationCommandHandler;
import org.eclipse.edc.connector.controlplane.contract.observe.ContractNegotiationObservableImpl;
import org.eclipse.edc.connector.controlplane.contract.offer.ConsumerOfferResolverImpl;
import org.eclipse.edc.connector.controlplane.contract.policy.AgreementRetirementValidator;
import org.eclipse.edc.connector.controlplane.contract.policy.PolicyEquality;
import org.eclipse.edc.connector.controlplane.contract.spi.ContractOfferId;
import org.eclipse.edc.connector.controlplane.contract.spi.negotiation.store.ContractNegotiationStore;
import org.eclipse.edc.connector.controlplane.contract.spi.policy.ApprovalContractNegotiationPolicyContext;
import org.eclipse.edc.connector.controlplane.contract.spi.policy.ContractNegotiationPolicyContext;
import org.eclipse.edc.connector.controlplane.contract.spi.policy.TransferProcessPolicyContext;
import org.eclipse.edc.connector.controlplane.contract.spi.types.agreement.ContractAgreement;
import org.eclipse.edc.connector.controlplane.contract.spi.types.agreement.ContractAgreementMessage;
import org.eclipse.edc.connector.controlplane.contract.spi.types.agreement.ContractAgreementVerificationMessage;
import org.eclipse.edc.connector.controlplane.contract.spi.types.agreement.ContractNegotiationEventMessage;
import org.eclipse.edc.connector.controlplane.contract.spi.types.command.InitiateNegotiationCommand;
import org.eclipse.edc.connector.controlplane.contract.spi.types.negotiation.ContractNegotiation;
import org.eclipse.edc.connector.controlplane.contract.spi.types.negotiation.ContractNegotiationStates;
import org.eclipse.edc.connector.controlplane.contract.spi.types.negotiation.ContractRequest;
import org.eclipse.edc.connector.controlplane.contract.spi.types.negotiation.ContractRequestMessage;
import org.eclipse.edc.connector.controlplane.contract.spi.types.offer.ContractDefinition;
import org.eclipse.edc.connector.controlplane.contract.spi.types.offer.ContractOffer;
import org.eclipse.edc.connector.controlplane.contract.spi.types.protocol.ContractNegotiationAck;
import org.eclipse.edc.connector.controlplane.contract.spi.validation.ContractValidationService;
import org.eclipse.edc.connector.controlplane.contract.validation.ContractValidationServiceImpl;
import org.eclipse.edc.connector.controlplane.defaults.storage.assetindex.InMemoryAssetIndex;
import org.eclipse.edc.connector.controlplane.defaults.storage.contractdefinition.InMemoryContractDefinitionStore;
import org.eclipse.edc.connector.controlplane.defaults.storage.contractnegotiation.InMemoryContractNegotiationStore;
import org.eclipse.edc.connector.controlplane.defaults.storage.policydefinition.InMemoryPolicyDefinitionStore;
import org.eclipse.edc.connector.controlplane.policy.spi.PolicyDefinition;
import org.eclipse.edc.connector.controlplane.services.contractnegotiation.ContractNegotiationProtocolServiceImpl;
import org.eclipse.edc.connector.controlplane.services.protocol.ProtocolTokenValidatorImpl;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.ProtocolRemoteMessageDispatcher;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.ProtocolResponseBodyExtractor;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.ProtocolTokenValidator;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.RequestFactory;
import org.eclipse.edc.connector.core.agent.ParticipantAgentServiceImpl;
import org.eclipse.edc.connector.core.profile.DataspaceProfileContextRegistryImpl;
import org.eclipse.edc.controlplane.ProtocolRemoteMessage;
import org.eclipse.edc.json.JacksonTypeManager;
import org.eclipse.edc.participant.spi.ParticipantAgent;
import org.eclipse.edc.participant.spi.ParticipantAgentPolicyContext;
import org.eclipse.edc.participantcontext.spi.identity.ParticipantIdentityResolver;
import org.eclipse.edc.participantcontext.spi.types.ParticipantContext;
import org.eclipse.edc.participantcontext.spi.types.ParticipantContextState;
import org.eclipse.edc.policy.context.request.RequestScopeExtractorRegistryImpl;
import org.eclipse.edc.policy.engine.PolicyEngineImpl;
import org.eclipse.edc.policy.engine.RuleBindingRegistryImpl;
import org.eclipse.edc.policy.model.Action;
import org.eclipse.edc.policy.model.Permission;
import org.eclipse.edc.policy.model.Policy;
import org.eclipse.edc.policy.model.PolicyType;
import org.eclipse.edc.protocol.dsp.spi.type.Dsp2025Constants;
import org.eclipse.edc.protocol.spi.DataspaceProfileContext;
import org.eclipse.edc.query.CriterionOperatorRegistryImpl;
import org.eclipse.edc.spi.iam.IdentityService;
import org.eclipse.edc.spi.iam.TokenParameters;
import org.eclipse.edc.spi.iam.TokenRepresentation;
import org.eclipse.edc.spi.monitor.Monitor;
import org.eclipse.edc.spi.query.Criterion;
import org.eclipse.edc.spi.query.CriterionOperatorRegistry;
import org.eclipse.edc.spi.response.StatusResult;
import org.eclipse.edc.spi.result.ServiceFailure;
import org.eclipse.edc.spi.result.ServiceResult;
import org.eclipse.edc.spi.retry.ExponentialWaitStrategy;
import org.eclipse.edc.spi.telemetry.Telemetry;
import org.eclipse.edc.statemachine.retry.EntityRetryProcessConfiguration;
import org.eclipse.edc.transaction.spi.NoopTransactionContext;

import java.net.URI;
import java.time.Clock;
import java.util.Arrays;
import java.util.List;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;
import java.util.function.BiFunction;

import static org.eclipse.edc.jsonld.spi.PropertyAndTypeNames.ODRL_USE_ACTION_ATTRIBUTE;

/** Separate EDC stores and processors. The initial request crosses the provider's HTTPS endpoint. */
final class Negotiation implements ProtocolRemoteMessageDispatcher {
    private static final String PROVIDER = "urn:example:provider";
    private static final String CONSUMER = "urn:example:consumer";
    private static final String ASSET = "urn:example:edc-buoy";
    private static final String OFFER = "urn:example:buoy-offer";
    private static final String PROFILE = Dsp2025Constants.DATASPACE_HTTP_PROFILE_2025_1;

    private final IdentityService identity;
    private final URI base;
    private final BiFunction<String, byte[], byte[]> initialTransport;
    private final JacksonTypeManager json = new JacksonTypeManager();
    private final Clock clock = Clock.systemUTC();
    private final Monitor monitor = new Monitor() { };
    private final Telemetry telemetry = new Telemetry();
    private final CriterionOperatorRegistry operators = CriterionOperatorRegistryImpl.ofDefaults();
    private final AssetIndex assets = new InMemoryAssetIndex(operators, monitor);
    private final InMemoryContractDefinitionStore definitions = new InMemoryContractDefinitionStore(operators);
    private final InMemoryPolicyDefinitionStore policies = new InMemoryPolicyDefinitionStore(operators);
    private final ContractOfferId nativeId = ContractOfferId.create("buoy-v2", ASSET);
    private final ConsumerOfferResolverImpl nativeOffers = new ConsumerOfferResolverImpl(definitions, policies);
    private final PolicyEngineImpl engine = new PolicyEngineImpl(new RuleBindingRegistryImpl());
    private final ContractValidationService validation = new ContractValidationServiceImpl(
            assets, engine, new PolicyEquality(json));
    private final ProtocolTokenValidator tokens;
    private final Side consumer;
    private final Side provider;
    private ContractOffer selected;
    private volatile String approvedOfferId;
    private ServiceFailure.Reason denial;
    private boolean policyDenied;

    Negotiation(IdentityService identity, URI base, BiFunction<String, byte[], byte[]> initialTransport) {
        this.identity = identity;
        this.base = base;
        this.initialTransport = initialTransport;
        var profiles = new DataspaceProfileContextRegistryImpl();
        profiles.register(new DataspaceProfileContext(PROFILE, Dsp2025Constants.V_2025_1,
                () -> address(PROVIDER), claims -> claims.getStringClaim("sub"),
                Dsp2025Constants.DSP_NAMESPACE_V_2025_1, List.of("https://w3id.org/dspace/2025/1/context.jsonld"), List.of()));
        tokens = new ProtocolTokenValidatorImpl(identity, new RequestScopeExtractorRegistryImpl(),
                monitor, new ParticipantAgentServiceImpl(), profiles);
        configureProvider();
        consumer = new Side(CONSUMER);
        provider = new Side(PROVIDER);
    }

    private void configureProvider() {
        engine.registerScope(CatalogPolicyContext.CATALOG_SCOPE, CatalogPolicyContext.class);
        engine.registerScope(ContractNegotiationPolicyContext.NEGOTIATION_SCOPE, ContractNegotiationPolicyContext.class);
        engine.registerScope(ApprovalContractNegotiationPolicyContext.APPROVAL_SCOPE, ApprovalContractNegotiationPolicyContext.class);
        engine.registerScope(TransferProcessPolicyContext.TRANSFER_SCOPE, TransferProcessPolicyContext.class);
        for (var scope : List.of(CatalogPolicyContext.CATALOG_SCOPE, ContractNegotiationPolicyContext.NEGOTIATION_SCOPE,
                ApprovalContractNegotiationPolicyContext.APPROVAL_SCOPE, TransferProcessPolicyContext.TRANSFER_SCOPE)) {
            engine.bindScope(ODRL_USE_ACTION_ATTRIBUTE, scope);
        }
        // Reject unsupported rules before EDC filters the policy by evaluation scope.
        engine.registerPreValidator(ParticipantAgentPolicyContext.class, (policy, context) -> buoyRules(policy));
        engine.registerPreValidator(TransferProcessPolicyContext.class, new AgreementRetirementValidator<>());
        engine.registerFunction(ParticipantAgentPolicyContext.class, Permission.class, (rule, context) -> {
            var participant = context.participantAgent().getIdentity();
            if (context instanceof CatalogPolicyContext && "urn:example:other".equals(participant)) {
                policyDenied = true;
            }
            return CONSUMER.equals(participant);
        });

        var metadata = DataplaneMetadata.Builder.newInstance().property("type", "HttpData")
                .property("endpoint", base.resolve("/data").toString()).build();
        check(assets.create(Asset.Builder.newInstance().id(ASSET).participantContextId(PROVIDER)
                .dataplaneMetadata(metadata).build()).succeeded());
        for (var id : List.of("buoy-access", "buoy-contract")) {
            var policy = Policy.Builder.newInstance().type(PolicyType.OFFER).assigner(PROVIDER)
                    .permission(Permission.Builder.newInstance().action(Action.Builder.newInstance()
                            .type(ODRL_USE_ACTION_ATTRIBUTE).build()).build()).build();
            check(policies.create(PolicyDefinition.Builder.newInstance().id(id).participantContextId(PROVIDER)
                    .policy(policy).build()).succeeded());
        }
        check(definitions.save(ContractDefinition.Builder.newInstance().id(nativeId.definitionPart()).participantContextId(PROVIDER)
                .assetsSelectorCriterion(new Criterion("id", "=", ASSET)).accessPolicyId("buoy-access")
                .contractPolicyId("buoy-contract").build()).succeeded());
    }

    private static boolean buoyRules(Policy policy) {
        if (policy == null || !PROVIDER.equals(policy.getAssigner()) || policy.getPermissions().size() != 1
                || !policy.getProhibitions().isEmpty() || !policy.getObligations().isEmpty()
                || !policy.getProfiles().isEmpty() || policy.getInheritsFrom() != null) {
            return false;
        }
        var rule = policy.getPermissions().get(0);
        var action = rule.getAction();
        return action != null && ODRL_USE_ACTION_ATTRIBUTE.equals(action.getType()) && action.getConstraint() == null
                && action.getIncludedIn() == null && rule.getConstraints().isEmpty() && rule.getDuties().isEmpty();
    }

    private static boolean buoyOffer(Policy policy) {
        return buoyRules(policy) && policy.getType() == PolicyType.OFFER
                && policy.getTarget() == null && policy.getAssignee() == null;
    }

    static ContractOffer select(Catalog catalog) {
        check("urn:example:dsp-catalog".equals(catalog.getId()) && PROVIDER.equals(catalog.getParticipantId()));
        check(catalog.getDataServices().size() == 1);
        var service = catalog.getDataServices().get(0);
        check("urn:example:dsp-service".equals(service.getId()) && "https://connector.example/dsp".equals(service.getEndpointUrl()));
        var candidates = catalog.getDatasets().stream()
                .filter(d -> ASSET.equals(d.getId()) || d.getOffers().containsKey(OFFER)).toList();
        check(candidates.size() == 1);
        var dataset = candidates.get(0);
        check(ASSET.equals(dataset.getId()) && "v2.0.0".equals(dataset.getProperty("http://www.w3.org/ns/dcat#version"))
                && dataset.getDistributions().size() == 1 && dataset.getOffers().size() == 1);
        var distribution = dataset.getDistributions().get(0);
        check("https://example.com/transfer/buoy-pull".equals(distribution.getFormat())
                && service.getId().equals(distribution.getDataService().getId()));
        var offer = dataset.getOffers().entrySet().iterator().next();
        check(OFFER.equals(offer.getKey()) && buoyOffer(offer.getValue()));
        return ContractOffer.Builder.newInstance().id(offer.getKey()).assetId(dataset.getId()).policy(offer.getValue()).build();
    }

    private final class Side {
        final ParticipantContext context;
        final ContractNegotiationStore store = new InMemoryContractNegotiationStore(clock, operators);
        final ContractNegotiationObservableImpl events = new ContractNegotiationObservableImpl();
        final ContractNegotiationProtocolServiceImpl protocol;
        final NegotiationProcessorsImpl processors;
        String pid;

        Side(String id) {
            context = ParticipantContext.Builder.newInstance().id(id).identity(id).state(ParticipantContextState.ACTIVATED).build();
            protocol = new ContractNegotiationProtocolServiceImpl(store, new NoopTransactionContext(), validation,
                    (participant, alias) -> {
                        if (!PROVIDER.equals(id) || !id.equals(participant) || !OFFER.equals(alias)) {
                            return ServiceResult.notFound("Unmapped offer");
                        }
                        var resolved = nativeOffers.resolveOffer(participant, nativeId.toString());
                        if (resolved.failed() || !buoyOffer(resolved.getContent().getAccessPolicy())
                                || !buoyOffer(resolved.getContent().getContractPolicy())) {
                            return ServiceResult.notFound("Unknown provider policy");
                        }
                        return resolved;
                    }, tokens, events, resolver(), monitor, telemetry);
            processors = new NegotiationProcessorsImpl(monitor, (participant, protocol) -> () -> address(participant),
                    events, store, resolver(), clock, Negotiation.this,
                    new EntityRetryProcessConfiguration(1, () -> new ExponentialWaitStrategy(1)));
        }

        ContractNegotiation current() {
            return store.findById(pid);
        }

        boolean finalized(String agreementId) {
            var negotiation = current();
            if (negotiation == null || negotiation.getState() != ContractNegotiationStates.FINALIZED.code()) {
                return false;
            }
            var agreement = negotiation.getContractAgreement();
            var policy = agreement.getPolicy();
            return agreementId.equals(agreement.getAgreementId()) && context.getId().equals(agreement.getParticipantContextId())
                    && CONSUMER.equals(agreement.getConsumerId()) && PROVIDER.equals(agreement.getProviderId())
                    && ASSET.equals(agreement.getAssetId()) && buoyRules(policy) && policy.getType() == PolicyType.CONTRACT
                    && CONSUMER.equals(policy.getAssignee()) && ASSET.equals(policy.getTarget());
        }
    }

    public ContractAgreement negotiate(Catalog catalog) throws Exception {
        selected = select(catalog);
        var request = ContractRequest.Builder.newInstance().profile(PROFILE).counterPartyAddress(address(PROVIDER))
                .contractOffer(selected).build();
        var command = new InitiateNegotiationCommand(consumer.context, request);
        check(new InitiateNegotiationCommandHandler(consumer.store, consumer.events, telemetry, monitor).handle(command).succeeded());
        consumer.pid = command.getEntityId();
        advance(consumer.processors.processInitial(consumer.current()));
        advance(consumer.processors.processRequesting(consumer.current()));
        provider.pid = consumer.current().getCorrelationId();
        check(!new ContractNegotiationApprovalGuard(engine, assets, definitions, monitor).test(provider.current()));
        advance(provider.processors.processRequested(provider.current()));
        advance(provider.processors.processAgreeing(provider.current()));
        advance(consumer.processors.processAgreed(consumer.current()));
        advance(consumer.processors.processVerifying(consumer.current()));
        advance(provider.processors.processVerified(provider.current()));
        advance(provider.processors.processFinalizing(provider.current()));
        var agreement = provider.current().getContractAgreement();
        check(finalized(agreement.getAgreementId()));
        return agreement;
    }

    private static void advance(CompletableFuture<StatusResult<Void>> step) throws Exception {
        check(step.get(10, TimeUnit.SECONDS).succeeded());
    }

    private static void check(boolean valid) {
        if (!valid) {
            throw new IllegalStateException("EDC Buoy negotiation failed");
        }
    }

    public byte[] probe(String alias) {
        var offer = ContractOffer.Builder.newInstance().id(alias).assetId(selected.getAssetId()).policy(selected.getPolicy()).build();
        var pid = UUID.randomUUID().toString();
        var message = ContractRequestMessage.Builder.newInstance().type(ContractRequestMessage.Type.INITIAL)
                .protocol(PROFILE).contractOffer(offer).callbackAddress(address(CONSUMER))
                .counterPartyAddress(address(PROVIDER)).counterPartyId(PROVIDER).processId(pid).consumerPid(pid).build();
        return json.writeValueAsBytes(message);
    }

    // Both endpoints use EDC's mapper. Reject fields that a round trip would silently discard.
    private <T> T decode(byte[] bytes, Class<T> type) {
        var message = json.readValue(bytes, type);
        check(Arrays.equals(bytes, json.writeValueAsBytes(message)));
        return message;
    }

    public synchronized byte[] receive(String token, byte[] initial) {
        denial = null;
        policyDenied = false;
        var message = decode(initial, ContractRequestMessage.class);
        var offer = message.getContractOffer();
        var pid = message.getConsumerPid();
        check(message.getType() == ContractRequestMessage.Type.INITIAL && message.getProviderPid() == null
                && pid.equals(message.getProcessId()) && PROFILE.equals(message.getProtocol())
                && PROVIDER.equals(message.getCounterPartyId()) && address(PROVIDER).equals(message.getCounterPartyAddress())
                && address(CONSUMER).equals(message.getCallbackAddress())
                && ASSET.equals(offer.getAssetId()) && buoyOffer(offer.getPolicy()));
        var result = provider.protocol.notifyRequested(provider.context, message,
                TokenRepresentation.Builder.newInstance().token(token).build());
        if (result.failed()) {
            check(switch (result.reason()) {
                case UNAUTHORIZED -> OFFER.equals(offer.getId());
                case BAD_REQUEST -> policyDenied;
                case NOT_FOUND -> !OFFER.equals(offer.getId());
                default -> false;
            });
            denial = result.reason();
            return null;
        }
        var accepted = result.getContent();
        check(pid.equals(accepted.getCorrelationId()) && accepted.getState() == ContractNegotiationStates.REQUESTED.code()
                && nativeId.toString().equals(accepted.getLastContractOffer().getId()));
        approvedOfferId = offer.getId();
        return json.writeValueAsBytes(ContractNegotiationAck.Builder.newInstance().providerPid(accepted.getId())
                .consumerPid(pid).state(accepted.stateAsString()).build());
    }

    public synchronized void checkDenial(String reason) {
        check(denial == switch (reason) {
            case "missing", "signature", "issuer", "audience", "participant", "expiry" -> ServiceFailure.Reason.UNAUTHORIZED;
            case "unauthorized" -> ServiceFailure.Reason.BAD_REQUEST;
            case "unmapped-offer" -> ServiceFailure.Reason.NOT_FOUND;
            default -> throw new IllegalArgumentException("Unknown denial control");
        });
        denial = null;
    }

    @Override
    public <T, M extends ProtocolRemoteMessage> CompletableFuture<StatusResult<T>> dispatch(
            String sender, Class<T> response, M message) {
        var recipient = message.getCounterPartyId();
        check(PROFILE.equals(message.getProtocol()) && address(recipient).equals(message.getCounterPartyAddress()));
        check(side(sender) != side(recipient));
        var credentials = identity.obtainClientCredentials(sender, TokenParameters.Builder.newInstance().claims("aud", recipient).build());
        check(credentials.succeeded());
        var token = credentials.getContent();
        ServiceResult<ContractNegotiation> result;
        if (PROVIDER.equals(recipient) && message instanceof ContractRequestMessage initial) {
            var bytes = initialTransport.apply(token.getToken(), json.writeValueAsBytes(initial));
            var ack = decode(bytes, ContractNegotiationAck.class);
            check(initial.getConsumerPid().equals(ack.getConsumerPid()) && ack.getProviderPid() != null
                    && ContractNegotiationStates.REQUESTED.name().equals(ack.getState()));
            return CompletableFuture.completedFuture(StatusResult.success(response.cast(ack)));
        } else if (CONSUMER.equals(recipient) && message instanceof ContractAgreementMessage agreement) {
            result = consumer.protocol.notifyAgreed(consumer.context, agreement, token);
        } else if (PROVIDER.equals(recipient) && message instanceof ContractAgreementVerificationMessage verification) {
            result = provider.protocol.notifyVerified(provider.context, verification, token);
        } else if (CONSUMER.equals(recipient) && message instanceof ContractNegotiationEventMessage event
                && event.getType() == ContractNegotiationEventMessage.Type.FINALIZED) {
            result = consumer.protocol.notifyFinalized(consumer.context, event, token);
        } else {
            throw new IllegalArgumentException("Unsupported negotiation message");
        }
        return CompletableFuture.completedFuture(result.succeeded()
                ? StatusResult.success(null) : StatusResult.fatalError("EDC rejected negotiation message"));
    }

    @Override
    public <M extends ProtocolRemoteMessage, RSP, REQ, RB> void registerMessage(Class<M> type,
            RequestFactory<M, REQ> requestFactory, ProtocolResponseBodyExtractor<RB, RSP> responseExtractor) {
        throw new UnsupportedOperationException();
    }

    public boolean finalized(String agreementId) {
        return agreementId != null && consumer.pid != null && provider.pid != null
                && consumer.finalized(agreementId) && provider.finalized(agreementId)
                && OFFER.equals(approvedOfferId) && approvedOfferId.equals(consumer.current().getLastContractOffer().getId())
                && nativeId.toString().equals(provider.current().getLastContractOffer().getId());
    }

    public String approvedOfferId() {
        return approvedOfferId;
    }

    public String nativeDefinitionId() {
        return ContractOfferId.parseId(provider.current().getLastContractOffer().getId()).getContent().definitionPart();
    }

    public Map<String, String> binding() {
        var nativeOffer = provider.current().getLastContractOffer();
        var definition = definitions.findById(PROVIDER, nativeDefinitionId());
        var action = nativeOffer.getPolicy().getPermissions().get(0).getAction();
        return Map.of("offer", approvedOfferId(), "definition", definition.getId(), "asset", nativeOffer.getAssetId(),
                "accessPolicy", definition.getAccessPolicyId(), "contractPolicy", definition.getContractPolicyId(),
                "action", action.getType());
    }

    public boolean authorizeTransfer(String agreementId, String participant) {
        return participant != null && finalized(agreementId) && validation.validateAgreement(
                new ParticipantAgent(participant, Map.of(), Map.of()), provider.current().getContractAgreement()).succeeded();
    }

    ContractAgreement consumerAgreement(String agreementId) {
        check(finalized(agreementId));
        return consumer.current().getContractAgreement();
    }

    private String address(String id) {
        return base.resolve(PROVIDER.equals(id) ? "/provider" : "/consumer").toString();
    }

    private Side side(String id) {
        return switch (id) {
            case CONSUMER -> consumer;
            case PROVIDER -> provider;
            default -> throw new IllegalArgumentException("Unknown participant");
        };
    }

    ContractNegotiationStore store(String participant) { return side(participant).store; }
    ContractValidationService validation() { return validation; }
    ProtocolTokenValidator tokens() { return tokens; }
    AssetIndex assets() { return assets; }
    ParticipantContext context(String id) { return side(id).context; }
    ParticipantIdentityResolver resolver() { return (id, protocol) -> side(id).context.getIdentity(); }
}
