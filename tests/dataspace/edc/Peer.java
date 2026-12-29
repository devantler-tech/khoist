import java.net.URI;
import java.time.Clock;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.function.Supplier;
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
import org.eclipse.edc.connector.controlplane.contract.policy.PolicyArchiveImpl;
import org.eclipse.edc.connector.controlplane.contract.policy.PolicyEquality;
import org.eclipse.edc.connector.controlplane.contract.spi.ContractOfferId;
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
import org.eclipse.edc.connector.controlplane.contract.spi.validation.ContractValidationService;
import org.eclipse.edc.connector.controlplane.contract.validation.ContractValidationServiceImpl;
import org.eclipse.edc.connector.controlplane.defaults.storage.assetindex.InMemoryAssetIndex;
import org.eclipse.edc.connector.controlplane.defaults.storage.contractdefinition.InMemoryContractDefinitionStore;
import org.eclipse.edc.connector.controlplane.defaults.storage.contractnegotiation.InMemoryContractNegotiationStore;
import org.eclipse.edc.connector.controlplane.defaults.storage.policydefinition.InMemoryPolicyDefinitionStore;
import org.eclipse.edc.connector.controlplane.defaults.storage.transferprocess.InMemoryTransferProcessStore;
import org.eclipse.edc.connector.controlplane.policy.spi.PolicyDefinition;
import org.eclipse.edc.connector.controlplane.services.contractnegotiation.ContractNegotiationProtocolServiceImpl;
import org.eclipse.edc.connector.controlplane.services.protocol.ProtocolTokenValidatorImpl;
import org.eclipse.edc.connector.controlplane.services.spi.contractnegotiation.ContractNegotiationProtocolService;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.ProtocolRemoteMessageDispatcher;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.ProtocolTokenValidator;
import org.eclipse.edc.connector.controlplane.services.spi.transferprocess.TransferProcessProtocolService;
import org.eclipse.edc.connector.controlplane.services.transferprocess.TransferProcessProtocolServiceImpl;
import org.eclipse.edc.connector.controlplane.services.transferprocess.TransferProcessProviderFactory;
import org.eclipse.edc.connector.controlplane.transfer.command.handlers.CompleteTransferCommandHandler;
import org.eclipse.edc.connector.controlplane.transfer.command.handlers.InitiateTransferCommandHandler;
import org.eclipse.edc.connector.controlplane.transfer.dataaddress.VaultDataAddressStore;
import org.eclipse.edc.connector.controlplane.transfer.observe.TransferProcessObservableImpl;
import org.eclipse.edc.connector.controlplane.transfer.processors.TransferProcessorsImpl;
import org.eclipse.edc.connector.controlplane.transfer.spi.flow.DataFlowController;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.DataFlowResponse;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.TransferProcess;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.TransferProcessStates;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.TransferRequest;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.command.CompleteTransferCommand;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.command.InitiateTransferCommand;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.protocol.TransferCompletionMessage;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.protocol.TransferRequestMessage;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.protocol.TransferStartMessage;
import org.eclipse.edc.connector.core.agent.ParticipantAgentServiceImpl;
import org.eclipse.edc.connector.core.profile.DataspaceProfileContextRegistryImpl;
import org.eclipse.edc.controlplane.DataAddress;
import org.eclipse.edc.controlplane.ProcessRemoteMessage;
import org.eclipse.edc.json.JacksonTypeManager;
import org.eclipse.edc.json.JsonMapperFactory;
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
import org.eclipse.edc.protocol.spi.ProtocolWebhookResolver;
import org.eclipse.edc.query.CriterionOperatorRegistryImpl;
import org.eclipse.edc.spi.iam.IdentityService;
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
import org.eclipse.edc.statemachine.retry.EntityRetryProcessFactory;
import org.eclipse.edc.transaction.spi.NoopTransactionContext;
import org.eclipse.edc.vault.InMemoryVault;

import static org.eclipse.edc.jsonld.spi.PropertyAndTypeNames.ODRL_USE_ACTION_ATTRIBUTE;
import static org.eclipse.edc.spi.constants.CoreConstants.EDC_NAMESPACE;

/** One local EDC participant. The injected dispatcher is the only route to its counterparty. */
final class Peer implements DataFlowController {
    private static final String PROVIDER = "urn:example:provider";
    private static final String CONSUMER = "urn:example:consumer";
    private static final String ASSET = "urn:example:edc-buoy";
    private static final String OFFER = "urn:example:buoy-offer";
    private static final String PROTOCOL = Dsp2025Constants.DATASPACE_PROTOCOL_HTTP_V_2025_1;
    private static final String FORMAT = "https://example.com/transfer/buoy-pull";
    private static final Map<String, String> TRANSPORT = Map.of(FORMAT, "HttpData-PULL");
    private static final String ENDPOINT_TYPE = EDC_NAMESPACE + "HttpData";
    private final boolean provider;
    private final URI providerBase;
    private final URI consumerBase;
    private final ParticipantContext context;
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
            assets, engine, new PolicyEquality(new JacksonTypeManager()));
    private final ProtocolTokenValidator tokens;
    private final InMemoryContractNegotiationStore contracts = new InMemoryContractNegotiationStore(clock, operators);
    private final InMemoryTransferProcessStore processes = new InMemoryTransferProcessStore(clock, operators);
    private final ContractNegotiationObservableImpl contractEvents = new ContractNegotiationObservableImpl();
    private final TransferProcessObservableImpl transferEvents = new TransferProcessObservableImpl();
    private final ContractNegotiationProtocolService negotiations;
    private final TransferProcessProtocolService transfers;
    private final NegotiationProcessorsImpl negotiationSteps;
    private final TransferProcessorsImpl transferSteps;
    private final VaultDataAddressStore addresses;
    private volatile String negotiationId;
    private volatile String transferId;
    private volatile String alias;
    private volatile boolean policyDenied;
    private volatile boolean earlyRejected;
    private volatile boolean wrongParticipantRejected;
    private volatile CountDownLatch outgoing = new CountDownLatch(0);

    Peer(boolean provider, IdentityService identity, URI providerBase, URI consumerBase,
         ProtocolRemoteMessageDispatcher dispatcher) {
        this.provider = provider;
        this.providerBase = providerBase;
        this.consumerBase = consumerBase;
        var id = provider ? PROVIDER : CONSUMER;
        var callback = (provider ? providerBase : consumerBase).toString();
        context = ParticipantContext.Builder.newInstance().id(id).identity(id).state(ParticipantContextState.ACTIVATED).build();
        var profiles = new DataspaceProfileContextRegistryImpl();
        profiles.register(new DataspaceProfileContext(PROTOCOL, Dsp2025Constants.V_2025_1,
                () -> callback, claims -> claims.getStringClaim("sub"), Dsp2025Constants.DSP_NAMESPACE_V_2025_1, List.of(), List.of()));
        tokens = new ProtocolTokenValidatorImpl(identity, new RequestScopeExtractorRegistryImpl(),
                monitor, new ParticipantAgentServiceImpl(), profiles);
        if (provider) {
            configureProvider();
        }
        ParticipantIdentityResolver resolver = (participant, protocol) -> context.getIdentity();
        ProtocolWebhookResolver webhooks = (participant, protocol) -> () -> callback;
        var retry = new EntityRetryProcessConfiguration(0, () -> new ExponentialWaitStrategy(1));
        var vault = new InMemoryVault(monitor, () -> ServiceResult.success(context));
        addresses = new VaultDataAddressStore(vault, JsonMapperFactory::defaultJsonMapper);
        negotiations = negotiationService(resolver);
        transfers = transferService(resolver);
        negotiationSteps = new NegotiationProcessorsImpl(monitor, webhooks, contractEvents, contracts,
                resolver, clock, dispatcher, retry);
        transferSteps = new TransferProcessorsImpl(new PolicyArchiveImpl(contracts),
                new EntityRetryProcessFactory(monitor, clock, retry), this, addresses, transferEvents, processes,
                monitor, assets, webhooks, dispatcher);
    }

    ParticipantContext context() { return context; }
    ContractNegotiationProtocolService negotiations() { return negotiations; }
    TransferProcessProtocolService transfers() { return transfers; }
    boolean policyDenied() { return policyDenied; }
    boolean earlyRejected() { return earlyRejected; }
    boolean wrongParticipantRejected() { return wrongParticipantRejected; }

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

        var metadata = DataplaneMetadata.Builder.newInstance().property("type", TRANSPORT.get(FORMAT))
                .property("endpoint", providerBase.resolve("/data").toString()).build();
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
        check(FORMAT.equals(distribution.getFormat())
                && service.getId().equals(distribution.getDataService().getId()));
        var offer = dataset.getOffers().entrySet().iterator().next();
        check(OFFER.equals(offer.getKey()) && buoyOffer(offer.getValue()));
        // The DSP request decoder reads the asset ID from the policy target. Leave the catalog offer untouched.
        return ContractOffer.Builder.newInstance().id(offer.getKey()).assetId(dataset.getId())
                .policy(offer.getValue().withTarget(dataset.getId())).build();
    }

    // EDC accepts repeat notifications idempotently. This one-shot fixture requires the next expected message.
    private boolean matches(ProcessRemoteMessage message, String id, String otherId) {
        return PROTOCOL.equals(message.getProtocol()) && id.equals(message.getProcessId())
                && id.equals(provider ? message.getProviderPid() : message.getConsumerPid())
                && otherId.equals(provider ? message.getConsumerPid() : message.getProviderPid());
    }

    private boolean expects(ProcessRemoteMessage message, ContractNegotiationStates state) {
        return negotiationAt(state) && matches(message, negotiationId, negotiation().getCorrelationId());
    }

    private ContractNegotiationProtocolService negotiationService(ParticipantIdentityResolver resolver) {
        return new ContractNegotiationProtocolServiceImpl(contracts, new NoopTransactionContext(), validation,
                (participant, offer) -> {
                    if (!provider || !PROVIDER.equals(participant) || !OFFER.equals(offer)) {
                        return ServiceResult.notFound("Unmapped offer");
                    }
                    var resolved = nativeOffers.resolveOffer(participant, nativeId.toString());
                    if (resolved.failed() || !buoyOffer(resolved.getContent().getAccessPolicy())
                            || !buoyOffer(resolved.getContent().getContractPolicy())) {
                        return ServiceResult.notFound("Unknown provider policy");
                    }
                    return resolved;
                }, tokens, contractEvents, resolver, monitor, telemetry) {
            @Override
            public synchronized ServiceResult<ContractNegotiation> notifyRequested(ParticipantContext participant,
                    ContractRequestMessage message, TokenRepresentation token) {
                if (!provider || negotiationId != null || message.getProviderPid() != null) {
                    return ServiceResult.conflict("Unexpected contract request");
                }
                var offer = message.getContractOffer();
                var policy = offer.getPolicy();
                if (!PROTOCOL.equals(message.getProtocol()) || !consumerBase.toString().equals(message.getCallbackAddress())
                        || !ASSET.equals(offer.getAssetId()) || !buoyRules(policy) || policy.getType() != PolicyType.OFFER
                        || !ASSET.equals(policy.getTarget()) || policy.getAssignee() != null) {
                    return ServiceResult.badRequest("Unexpected contract binding");
                }
                return super.notifyRequested(participant, message, token).onSuccess(n -> {
                    alias = offer.getId();
                    negotiationId = n.getId();
                });
            }

            @Override
            public synchronized ServiceResult<ContractNegotiation> notifyAgreed(ParticipantContext participant,
                    ContractAgreementMessage message, TokenRepresentation token) {
                awaitCommit();
                if (provider || !expects(message, ContractNegotiationStates.REQUESTED) || !bound(message.getContractAgreement())) {
                    return ServiceResult.conflict("Unexpected agreement");
                }
                return super.notifyAgreed(participant, message, token);
            }

            @Override
            public synchronized ServiceResult<ContractNegotiation> notifyVerified(ParticipantContext participant,
                    ContractAgreementVerificationMessage message, TokenRepresentation token) {
                awaitCommit();
                boolean early = expects(message, ContractNegotiationStates.REQUESTED);
                if (!provider || (!early && !expects(message, ContractNegotiationStates.AGREED))) {
                    return ServiceResult.conflict("Unexpected verification");
                }
                var result = super.notifyVerified(participant, message, token);
                if (result.failed() && result.reason() == ServiceFailure.Reason.BAD_REQUEST) {
                    if (early && negotiationAt(ContractNegotiationStates.REQUESTED)
                            && result.getFailureDetail().contains("negotiation cannot be verified")) {
                        earlyRejected = true;
                    } else if (negotiationAt(ContractNegotiationStates.AGREED)
                            && result.getFailureDetail().contains("Invalid counter-party identity")) {
                        wrongParticipantRejected = true;
                    }
                }
                return result;
            }

            @Override
            public synchronized ServiceResult<ContractNegotiation> notifyFinalized(ParticipantContext participant,
                    ContractNegotiationEventMessage message, TokenRepresentation token) {
                awaitCommit();
                if (provider || !expects(message, ContractNegotiationStates.VERIFIED)) {
                    return ServiceResult.conflict("Unexpected finalization");
                }
                return super.notifyFinalized(participant, message, token);
            }
        };
    }

    private TransferProcessProtocolService transferService(ParticipantIdentityResolver resolver) {
        return new TransferProcessProtocolServiceImpl(processes, new NoopTransactionContext(), contracts,
                validation, tokens, transferEvents, monitor, this, addresses,
                new TransferProcessProviderFactory(clock, telemetry, assets), resolver) {
            @Override
            public synchronized ServiceResult<TransferProcess> notifyRequested(ParticipantContext participant,
                    TransferRequestMessage message, TokenRepresentation token) {
                awaitCommit();
                if (!provider || !finalized() || transferId != null) {
                    return ServiceResult.conflict("Unexpected transfer request");
                }
                if (!PROTOCOL.equals(message.getProtocol()) || !consumerBase.toString().equals(message.getCallbackAddress())
                        || !agreementId().equals(message.getContractId()) || message.getDataAddress() != null
                        || !FORMAT.equals(message.getTransferType())) {
                    return ServiceResult.badRequest("Unexpected transfer binding");
                }
                return super.notifyRequested(participant, message, token).onSuccess(p -> transferId = p.getId());
            }

            @Override
            public synchronized ServiceResult<TransferProcess> notifyStarted(ParticipantContext participant,
                    TransferStartMessage message, TokenRepresentation token) {
                awaitCommit();
                if (provider || !transferAt(TransferProcessStates.REQUESTED)
                        || !matches(message, transferId, transfer().getCorrelationId())) {
                    return ServiceResult.conflict("Unexpected transfer start");
                }
                if (!validAddress(message.getDataAddress())) {
                    return ServiceResult.badRequest("Unexpected data address");
                }
                return super.notifyStarted(participant, message, token);
            }

            @Override
            public synchronized ServiceResult<TransferProcess> notifyCompleted(ParticipantContext participant,
                    TransferCompletionMessage message, TokenRepresentation token) {
                awaitCommit();
                if (!provider || !transferAt(TransferProcessStates.STARTED)
                        || !matches(message, transferId, transfer().getCorrelationId())) {
                    return ServiceResult.conflict("Unexpected transfer completion");
                }
                return super.notifyCompleted(participant, message, token);
            }
        };
    }

    private static void check(boolean valid) {
        if (!valid) {
            throw new IllegalStateException("EDC peer rejected transition");
        }
    }

    private static void advance(CompletableFuture<StatusResult<Void>> attempt) throws Exception {
        check(attempt.get(10, TimeUnit.SECONDS).succeeded());
    }

    // The next callback can arrive while EDC is still committing the previous HTTP acknowledgement.
    private void send(Supplier<CompletableFuture<StatusResult<Void>>> stage, String expected) throws Exception {
        var commit = new CountDownLatch(1);
        outgoing = commit;
        try {
            advance(stage.get());
            check(ready(expected));
        } finally {
            commit.countDown();
        }
    }

    private void awaitCommit() {
        try {
            check(outgoing.await(10, TimeUnit.SECONDS));
        } catch (InterruptedException interrupted) {
            Thread.currentThread().interrupt();
            throw new IllegalStateException("Interrupted EDC commit");
        }
    }

    private ContractNegotiation negotiation() { return contracts.findById(negotiationId); }
    private TransferProcess transfer() { return processes.findById(transferId); }

    private boolean negotiationAt(ContractNegotiationStates state) {
        return negotiationId != null && negotiation().getState() == state.code();
    }

    private boolean transferAt(TransferProcessStates state) {
        return transferId != null && transfer().getState() == state.code();
    }

    boolean ready(String state) {
        return switch (state) {
            case "REQUESTED", "AGREED", "VERIFIED", "FINALIZED" -> negotiationAt(ContractNegotiationStates.valueOf(state));
            case "TRANSFER_INITIAL" -> transferAt(TransferProcessStates.INITIAL);
            case "TRANSFER_REQUESTED" -> transferAt(TransferProcessStates.REQUESTED);
            case "STARTUP_REQUESTED", "STARTED", "COMPLETING_REQUESTED", "COMPLETED" -> transferAt(TransferProcessStates.valueOf(state));
            default -> false;
        };
    }

    ContractRequestMessage probe(Catalog catalog, String offerId) {
        check(!provider);
        var selected = select(catalog);
        var offer = ContractOffer.Builder.newInstance().id(offerId).assetId(selected.getAssetId()).policy(selected.getPolicy()).build();
        var pid = UUID.randomUUID().toString();
        return ContractRequestMessage.Builder.newInstance().type(ContractRequestMessage.Type.INITIAL)
                .protocol(PROTOCOL).contractOffer(offer).callbackAddress(consumerBase.toString())
                .counterPartyAddress(providerBase.toString()).counterPartyId(PROVIDER).processId(pid).consumerPid(pid).build();
    }

    ContractAgreementVerificationMessage earlyVerification() {
        check(!provider && (negotiationAt(ContractNegotiationStates.REQUESTED) || negotiationAt(ContractNegotiationStates.AGREED)));
        var current = negotiation();
        return ContractAgreementVerificationMessage.Builder.newInstance().protocol(PROTOCOL)
                .counterPartyAddress(providerBase.toString()).counterPartyId(PROVIDER)
                .policy(current.getLastContractOffer().getPolicy()).processId(current.getCorrelationId())
                .providerPid(current.getCorrelationId()).consumerPid(current.getId()).build();
    }

    void request(Catalog catalog) throws Exception {
        check(!provider && negotiationId == null);
        var selected = select(catalog);
        alias = selected.getId();
        var request = ContractRequest.Builder.newInstance().profile(PROTOCOL).counterPartyAddress(providerBase.toString())
                .contractOffer(selected).build();
        var command = new InitiateNegotiationCommand(context, request);
        check(new InitiateNegotiationCommandHandler(contracts, contractEvents, telemetry, monitor).handle(command).succeeded());
        negotiationId = command.getEntityId();
        advance(negotiationSteps.processInitial(negotiation()));
        send(() -> negotiationSteps.processRequesting(negotiation()), "REQUESTED");
        check(negotiation().getCorrelationId() != null);
    }

    void agree() throws Exception {
        check(provider && negotiationAt(ContractNegotiationStates.REQUESTED));
        check(!new ContractNegotiationApprovalGuard(engine, assets, definitions, monitor).test(negotiation()));
        advance(negotiationSteps.processRequested(negotiation()));
        send(() -> negotiationSteps.processAgreeing(negotiation()), "AGREED");
    }

    void verify() throws Exception {
        check(!provider && negotiationAt(ContractNegotiationStates.AGREED));
        advance(negotiationSteps.processAgreed(negotiation()));
        send(() -> negotiationSteps.processVerifying(negotiation()), "VERIFIED");
    }

    void finalizeAgreement() throws Exception {
        check(provider && negotiationAt(ContractNegotiationStates.VERIFIED));
        advance(negotiationSteps.processVerified(negotiation()));
        send(() -> negotiationSteps.processFinalizing(negotiation()), "FINALIZED");
        check(finalized());
    }

    private static boolean bound(ContractAgreement agreement) {
        var policy = agreement.getPolicy();
        return agreement.getAgreementId() != null && !agreement.isRetired()
                && CONSUMER.equals(agreement.getConsumerId()) && PROVIDER.equals(agreement.getProviderId())
                && ASSET.equals(agreement.getAssetId()) && buoyRules(policy) && policy.getType() == PolicyType.CONTRACT
                && CONSUMER.equals(policy.getAssignee()) && ASSET.equals(policy.getTarget());
    }

    boolean finalized() {
        if (!negotiationAt(ContractNegotiationStates.FINALIZED)) {
            return false;
        }
        var negotiation = negotiation();
        var agreement = negotiation.getContractAgreement();
        var expectedId = provider ? nativeId.toString() : OFFER;
        return bound(agreement) && context.getId().equals(agreement.getParticipantContextId())
                && OFFER.equals(alias) && expectedId.equals(negotiation.getLastContractOffer().getId());
    }

    String agreementId() {
        return negotiation().getContractAgreement().getAgreementId();
    }

    Map<String, String> binding() {
        check(provider && finalized());
        var nativeOffer = negotiation().getLastContractOffer();
        var definition = definitions.findById(PROVIDER, ContractOfferId.parseId(nativeOffer.getId()).getContent().definitionPart());
        var action = nativeOffer.getPolicy().getPermissions().get(0).getAction();
        return Map.of("offer", alias, "definition", definition.getId(), "asset", nativeOffer.getAssetId(),
                "accessPolicy", definition.getAccessPolicyId(), "contractPolicy", definition.getContractPolicyId(),
                "action", action.getType());
    }

    void requestTransfer() throws Exception {
        check(!provider && finalized() && transferId == null);
        // EDC resolves the local contract key to the shared agreement ID when sending the request.
        var request = TransferRequest.Builder.newInstance().profile(PROTOCOL).transferType(FORMAT)
                .contractId(negotiation().getContractAgreement().getId()).counterPartyAddress(providerBase.toString()).build();
        var command = new InitiateTransferCommand(context, request);
        check(new InitiateTransferCommandHandler(processes, transferEvents, clock, telemetry, monitor, contracts)
                .handle(command).succeeded());
        transferId = command.getEntityId();
        advance(transferSteps.processConsumerInitial(transfer()));
        send(() -> transferSteps.processRequesting(transfer()), "TRANSFER_REQUESTED");
        check(transfer().getCorrelationId() != null);
    }

    void start() throws Exception {
        check(provider && transferAt(TransferProcessStates.INITIAL));
        advance(transferSteps.processProviderInitial(transfer()));
        send(() -> transferSteps.processStarting(transfer()), "STARTED");
    }

    URI pull() throws Exception {
        check(!provider && transferAt(TransferProcessStates.STARTUP_REQUESTED));
        advance(transferSteps.processStartupRequested(transfer()));
        check(transferAt(TransferProcessStates.STARTED));
        var address = addresses.resolve(transfer()).orElseThrow(f -> new IllegalStateException("Missing pull address"));
        check(validAddress(address));
        return URI.create(address.getStringProperty("endpoint"));
    }

    void complete() throws Exception {
        if (provider) {
            check(transferAt(TransferProcessStates.COMPLETING_REQUESTED));
        } else {
            check(transferAt(TransferProcessStates.STARTED));
            check(new CompleteTransferCommandHandler(processes, transferEvents)
                    .handle(new CompleteTransferCommand(transferId)).succeeded());
        }
        advance(transferSteps.processCompleting(transfer()));
        check(completed());
    }

    boolean completed() {
        return finalized() && transferAt(TransferProcessStates.COMPLETED) && canHandle(transfer());
    }

    boolean dataAllowed(String id, String participant) {
        awaitCommit();
        return provider && transferAt(TransferProcessStates.STARTED) && agreementId().equals(id)
                && authorized(transfer(), participant);
    }

    private boolean authorized(TransferProcess process, String participant) {
        return participant != null && participant.equals(process.getClaims().get("sub")) && canHandle(process) && finalized()
                && validation.validateAgreement(new ParticipantAgent(participant, process.getClaims(), Map.of()),
                        negotiation().getContractAgreement()).succeeded();
    }

    private boolean validAddress(DataAddress address) {
        return address != null && ENDPOINT_TYPE.equals(address.getType())
                && providerBase.resolve("/data").toString().equals(address.getStringProperty("endpoint"));
    }

    @Override public Set<String> transferTypesFor(Asset asset) {
        return transferTypesFor(asset.getParticipantContextId(), asset.getId());
    }

    @Override public Set<String> transferTypesFor(String owner, String asset) {
        return PROVIDER.equals(owner) && ASSET.equals(asset) ? TRANSPORT.keySet() : Set.of();
    }

    @Override public boolean canHandle(TransferProcess process) {
        return ASSET.equals(process.getAssetId()) && FORMAT.equals(process.getTransferType())
                && context.getId().equals(process.getParticipantContextId())
                && negotiation().getContractAgreement().getId().equals(process.getContractId());
    }

    @Override public StatusResult<DataFlowResponse> prepare(TransferProcess process, Policy policy) {
        check(!provider && canHandle(process));
        return StatusResult.success(DataFlowResponse.Builder.newInstance().dataPlaneId("buoy-consumer").build());
    }

    @Override public StatusResult<DataFlowResponse> start(TransferProcess process, Policy policy) {
        if (!provider || !authorized(process, CONSUMER)) {
            return StatusResult.fatalError("Transfer denied");
        }
        var metadata = process.getDataplaneMetadata().getProperties();
        if (!TRANSPORT.get(process.getTransferType()).equals(metadata.get("type"))) {
            return StatusResult.fatalError("Unknown transport");
        }
        var address = DataAddress.Builder.newInstance().type(ENDPOINT_TYPE)
                .property(EDC_NAMESPACE + "endpoint", metadata.get("endpoint")).build();
        check(validAddress(address));
        return StatusResult.success(DataFlowResponse.Builder.newInstance().dataPlaneId("buoy-provider").dataAddress(address).build());
    }

    @Override public StatusResult<Void> started(TransferProcess process) {
        check(!provider && canHandle(process));
        return StatusResult.success();
    }

    @Override public StatusResult<Void> completed(TransferProcess process) {
        check(provider && canHandle(process) && transferAt(TransferProcessStates.COMPLETING_REQUESTED));
        return StatusResult.success();
    }

    @Override public StatusResult<Void> suspend(TransferProcess p) { return StatusResult.fatalError("Unsupported"); }
    @Override public StatusResult<DataFlowResponse> resume(TransferProcess p) { return StatusResult.fatalError("Unsupported"); }
    @Override public StatusResult<Void> terminate(TransferProcess p) { return StatusResult.fatalError("Unsupported"); }
}
