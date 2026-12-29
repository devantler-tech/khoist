import java.net.URI;
import java.time.Clock;
import java.util.Set;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;
import org.eclipse.edc.connector.controlplane.asset.spi.domain.Asset;
import org.eclipse.edc.connector.controlplane.catalog.spi.Catalog;
import org.eclipse.edc.connector.controlplane.contract.policy.PolicyArchiveImpl;
import org.eclipse.edc.connector.controlplane.contract.spi.types.agreement.ContractAgreement;
import org.eclipse.edc.connector.controlplane.defaults.storage.transferprocess.InMemoryTransferProcessStore;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.ProtocolRemoteMessageDispatcher;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.ProtocolResponseBodyExtractor;
import org.eclipse.edc.connector.controlplane.services.spi.protocol.RequestFactory;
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
import org.eclipse.edc.connector.controlplane.transfer.spi.types.protocol.TransferProcessAck;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.protocol.TransferRequestMessage;
import org.eclipse.edc.connector.controlplane.transfer.spi.types.protocol.TransferStartMessage;
import org.eclipse.edc.controlplane.DataAddress;
import org.eclipse.edc.controlplane.ProtocolRemoteMessage;
import org.eclipse.edc.json.JsonMapperFactory;
import org.eclipse.edc.policy.model.Policy;
import org.eclipse.edc.protocol.dsp.spi.type.Dsp2025Constants;
import org.eclipse.edc.query.CriterionOperatorRegistryImpl;
import org.eclipse.edc.spi.iam.IdentityService;
import org.eclipse.edc.spi.iam.TokenParameters;
import org.eclipse.edc.spi.monitor.Monitor;
import org.eclipse.edc.spi.response.StatusResult;
import org.eclipse.edc.spi.result.ServiceResult;
import org.eclipse.edc.spi.retry.ExponentialWaitStrategy;
import org.eclipse.edc.spi.telemetry.Telemetry;
import org.eclipse.edc.statemachine.retry.EntityRetryProcessConfiguration;
import org.eclipse.edc.statemachine.retry.EntityRetryProcessFactory;
import org.eclipse.edc.transaction.spi.NoopTransactionContext;
import org.eclipse.edc.vault.InMemoryVault;

/** Exchange EDC control messages in process. The consumer pulls the file over loopback HTTPS. */
public final class Transfer {
    private static final String PROVIDER = "urn:example:provider";
    private static final String CONSUMER = "urn:example:consumer";
    private static final String ASSET = "urn:example:edc-buoy";
    private static final String TYPE = "HttpData-PULL";
    private static final String PROFILE = Dsp2025Constants.DATASPACE_HTTP_PROFILE_2025_1;
    private final Negotiation negotiation;
    private final IdentityService identity;
    private final URI base;
    private volatile Exchange exchange;

    public Transfer(Negotiation negotiation, IdentityService identity, URI base) {
        if (base == null || base.getPort() <= 0 || base.getPort() > 65535
                || !base.toString().equals("https://127.0.0.1:" + base.getPort() + "/")) {
            throw new IllegalArgumentException("Expected a loopback HTTPS origin");
        }
        this.negotiation = negotiation;
        this.identity = identity;
        this.base = base;
    }

    public synchronized URI start(ContractAgreement agreement, Catalog catalog) throws Exception {
        var offer = Negotiation.select(catalog);
        var id = agreement.getAgreementId();
        check(exchange == null && !agreement.isRetired() && negotiation.authorizeTransfer(id, CONSUMER)
                && offer.getId().equals(negotiation.approvedOfferId()) && offer.getAssetId().equals(agreement.getAssetId())
                && PROVIDER.equals(agreement.getProviderId()) && CONSUMER.equals(agreement.getConsumerId()));
        var pending = new Exchange(agreement);
        var approved = pending.run();
        exchange = pending;
        return approved;
    }

    public boolean ready(String participant, String agreementId) {
        return CONSUMER.equals(participant) && exchange != null && exchange.agreement.getAgreementId().equals(agreementId)
                && exchange.started()
                && negotiation.authorizeTransfer(agreementId, participant);
    }

    public synchronized void complete(String agreementId) throws Exception {
        check(ready(CONSUMER, agreementId));
        exchange.complete();
    }

    private static void check(boolean valid) {
        if (!valid) {
            throw new IllegalStateException("EDC transfer rejected");
        }
    }

    private static void step(CompletableFuture<StatusResult<Void>> attempt, TransferProcess process,
                             TransferProcessStates expected) throws Exception {
        check(attempt.get(5, TimeUnit.SECONDS).succeeded() && process.getState() == expected.code());
    }

    private final class Exchange implements ProtocolRemoteMessageDispatcher, DataFlowController {
        private final Clock clock = Clock.systemUTC();
        private final Monitor monitor = new Monitor() { };
        private final Telemetry telemetry = new Telemetry();
        private final ContractAgreement agreement;
        private final Peer consumer = new Peer(CONSUMER);
        private final Peer provider = new Peer(PROVIDER);
        private String consumerPid;

        Exchange(ContractAgreement agreement) {
            this.agreement = agreement;
        }

        private final class Peer {
            final InMemoryTransferProcessStore store = new InMemoryTransferProcessStore(clock, CriterionOperatorRegistryImpl.ofDefaults());
            final TransferProcessObservableImpl events = new TransferProcessObservableImpl();
            final VaultDataAddressStore addresses;
            final TransferProcessProtocolServiceImpl protocol;
            final TransferProcessorsImpl processors;

            Peer(String participant) {
                var contracts = negotiation.store(participant);
                var vault = new InMemoryVault(monitor, () -> ServiceResult.success(negotiation.context(participant)));
                addresses = new VaultDataAddressStore(vault, JsonMapperFactory::defaultJsonMapper);
                protocol = new TransferProcessProtocolServiceImpl(store, new NoopTransactionContext(), contracts,
                        negotiation.validation(), negotiation.tokens(), events, monitor, Exchange.this, addresses,
                        new TransferProcessProviderFactory(clock, telemetry, negotiation.assets()), negotiation.resolver());
                var retry = new EntityRetryProcessConfiguration(0, () -> new ExponentialWaitStrategy(1));
                processors = new TransferProcessorsImpl(new PolicyArchiveImpl(contracts),
                        new EntityRetryProcessFactory(monitor, clock, retry), Exchange.this, addresses, events, store,
                        monitor, negotiation.assets(), (id, profile) -> () -> base.resolve("/consumer").toString(), Exchange.this);
            }
        }

        URI run() throws Exception {
            // The command uses the consumer's local key. EDC sends the shared agreement ID to the provider.
            var local = negotiation.consumerAgreement(agreement.getAgreementId());
            var request = TransferRequest.Builder.newInstance().profile(PROFILE).transferType(TYPE)
                    .contractId(local.getId()).counterPartyAddress(base.resolve("/provider").toString()).build();
            var command = new InitiateTransferCommand(negotiation.context(CONSUMER), request);
            var handler = new InitiateTransferCommandHandler(consumer.store, consumer.events, clock, telemetry,
                    monitor, negotiation.store(CONSUMER));
            check(handler.handle(command).succeeded());
            consumerPid = command.getEntityId();
            var c = consumerProcess();
            step(consumer.processors.processConsumerInitial(c), c, TransferProcessStates.REQUESTING);
            step(consumer.processors.processRequesting(c), c, TransferProcessStates.REQUESTED);
            var p = provider.store.findById(c.getCorrelationId());
            check(p != null && c.getId().equals(p.getCorrelationId()) && agreement.getId().equals(p.getContractId()));
            step(provider.processors.processProviderInitial(p), p, TransferProcessStates.STARTING);
            step(provider.processors.processStarting(p), p, TransferProcessStates.STARTED);
            c = consumerProcess();
            check(c.getState() == TransferProcessStates.STARTUP_REQUESTED.code());
            step(consumer.processors.processStartupRequested(c), c, TransferProcessStates.STARTED);
            var delivered = consumer.addresses.resolve(c).orElseThrow(f -> new IllegalStateException("No pull address"));
            check("HttpData".equals(delivered.getType()));
            return endpoint(delivered.getStringProperty("endpoint"));
        }

        private TransferProcess consumerProcess() {
            return consumer.store.findById(consumerPid);
        }

        boolean started() {
            var c = consumerProcess();
            var p = provider.store.findById(c.getCorrelationId());
            return p != null && agreement.getId().equals(p.getContractId()) && c.getId().equals(p.getCorrelationId())
                    && p.getState() == TransferProcessStates.STARTED.code()
                    && c.getState() == TransferProcessStates.STARTED.code();
        }

        void complete() throws Exception {
            var handler = new CompleteTransferCommandHandler(consumer.store, consumer.events);
            check(handler.handle(new CompleteTransferCommand(consumerPid)).succeeded());
            var c = consumerProcess();
            step(consumer.processors.processCompleting(c), c, TransferProcessStates.COMPLETED);
            var p = provider.store.findById(c.getCorrelationId());
            check(p.getState() == TransferProcessStates.COMPLETING_REQUESTED.code());
            step(provider.processors.processCompleting(p), p, TransferProcessStates.COMPLETED);
            check(consumerProcess().getState() == TransferProcessStates.COMPLETED.code()
                    && provider.store.findById(p.getId()).getState() == TransferProcessStates.COMPLETED.code());
        }

        private URI endpoint(Object value) {
            check(base.resolve("/data").toString().equals(value));
            return URI.create((String) value);
        }

        @Override
        public <T, M extends ProtocolRemoteMessage> CompletableFuture<StatusResult<T>> dispatch(
                String sender, Class<T> response, M message) {
            var recipient = message.getCounterPartyId();
            var path = PROVIDER.equals(recipient) ? "/provider" : "/consumer";
            check(PROFILE.equals(message.getProtocol()) && base.resolve(path).toString().equals(message.getCounterPartyAddress()));
            var params = TokenParameters.Builder.newInstance().claims("aud", recipient).build();
            var token = identity.obtainClientCredentials(sender, params)
                    .orElseThrow(f -> new IllegalStateException("No transfer credentials"));
            Object ack = null;
            if (message instanceof TransferRequestMessage request && CONSUMER.equals(sender) && PROVIDER.equals(recipient)) {
                check(agreement.getAgreementId().equals(request.getContractId()) && TYPE.equals(request.getTransferType())
                        && request.getDataAddress() == null);
                var accepted = provider.protocol.notifyRequested(negotiation.context(PROVIDER), request, token)
                        .orElseThrow(f -> new IllegalStateException("Provider refused transfer request"));
                ack = TransferProcessAck.Builder.newInstance().providerPid(accepted.getId())
                        .consumerPid(request.getConsumerPid()).state(accepted.stateAsString()).build();
            } else if (message instanceof TransferStartMessage start && PROVIDER.equals(sender) && CONSUMER.equals(recipient)) {
                check(consumer.protocol.notifyStarted(negotiation.context(CONSUMER), start, token).succeeded());
            } else if (message instanceof TransferCompletionMessage done && CONSUMER.equals(sender) && PROVIDER.equals(recipient)) {
                check(provider.protocol.notifyCompleted(negotiation.context(PROVIDER), done, token).succeeded());
            } else {
                throw new IllegalArgumentException("Unsupported transfer message");
            }
            return CompletableFuture.completedFuture(StatusResult.success(response.cast(ack)));
        }

        @Override
        public <M extends ProtocolRemoteMessage, RSP, REQ, RB> void registerMessage(Class<M> type,
                RequestFactory<M, REQ> requestFactory, ProtocolResponseBodyExtractor<RB, RSP> responseExtractor) {
            throw new UnsupportedOperationException();
        }

        @Override public Set<String> transferTypesFor(Asset asset) {
            return transferTypesFor(asset.getParticipantContextId(), asset.getId());
        }

        @Override public Set<String> transferTypesFor(String participant, String asset) {
            return PROVIDER.equals(participant) && ASSET.equals(asset) ? Set.of(TYPE) : Set.of();
        }

        @Override public boolean canHandle(TransferProcess process) {
            return ASSET.equals(process.getAssetId()) && TYPE.equals(process.getTransferType());
        }

        @Override public StatusResult<DataFlowResponse> prepare(TransferProcess process, Policy policy) {
            check(canHandle(process) && CONSUMER.equals(process.getParticipantContextId()));
            return StatusResult.success(DataFlowResponse.Builder.newInstance().dataPlaneId("buoy-consumer").build());
        }

        @Override public StatusResult<DataFlowResponse> start(TransferProcess process, Policy policy) {
            check(canHandle(process) && PROVIDER.equals(process.getParticipantContextId())
                    && negotiation.authorizeTransfer(agreement.getAgreementId(), CONSUMER));
            var metadata = process.getDataplaneMetadata().getProperties();
            check("HttpData".equals(metadata.get("type")));
            var address = DataAddress.Builder.newInstance().type("HttpData")
                    .property("endpoint", endpoint(metadata.get("endpoint")).toString()).build();
            return StatusResult.success(DataFlowResponse.Builder.newInstance().dataPlaneId("buoy-provider").dataAddress(address).build());
        }

        @Override public StatusResult<Void> started(TransferProcess process) {
            check(canHandle(process) && CONSUMER.equals(process.getParticipantContextId()));
            return StatusResult.success();
        }

        @Override public StatusResult<Void> suspend(TransferProcess p) { throw new UnsupportedOperationException(); }
        @Override public StatusResult<DataFlowResponse> resume(TransferProcess p) { throw new UnsupportedOperationException(); }
        @Override public StatusResult<Void> terminate(TransferProcess p) { throw new UnsupportedOperationException(); }
        @Override public StatusResult<Void> completed(TransferProcess process) {
            check(canHandle(process) && PROVIDER.equals(process.getParticipantContextId())
                    && agreement.getId().equals(process.getContractId()) && !ready(CONSUMER, agreement.getAgreementId()));
            return StatusResult.success();
        }
    }
}
