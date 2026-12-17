package blockchain

import (
	"context"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/elliotchance/orderedmap/v3"
	"github.com/ethereum/go-ethereum/accounts/abi/bind/v2"
	ethCommon "github.com/ethereum/go-ethereum/common"
	velacommon "github.com/HorizenOfficial/vela-common-go/common"
	"github.com/HorizenOfficial/vela/pkg/blockchain/contracts/processorendpoint"
	"github.com/HorizenOfficial/vela/pkg/common"
	cryptotypes "github.com/HorizenOfficial/vela/pkg/common/crypto"
	"github.com/HorizenOfficial/vela/pkg/common/testutil"
	"github.com/HorizenOfficial/vela/pkg/crypto"
)

func SetupNewBlockChainClientConnected(client ChainClient, ProcessorContractAddress ethCommon.Address, TeeSignerAddress ethCommon.Address, ManagerAccount *bind.TransactOpts) *BlockChainClient {
	blockchainClient := NewBlockChainClient(ProcessorContractAddress, TeeSignerAddress, "", nil)
	blockchainClient.client = client

	blockchainClient.processorBoundContract = blockchainClient.processorEndpoint.Instance(blockchainClient.client, ProcessorContractAddress)
	blockchainClient.teeAuthBoundContract = blockchainClient.teeAuthEndpoint.Instance(blockchainClient.client, TeeSignerAddress)

	blockchainClient.account = ManagerAccount
	blockchainClient.connected = true

	return blockchainClient
}

// MockClient is a mock implementation of the blockchain client for testing
type MockClient struct {
	mu               sync.RWMutex
	requests         *orderedmap.OrderedMap[common.RequestIdType, *common.Request]
	pendingRequests  *orderedmap.OrderedMap[common.RequestIdType, *common.Request]
	failedRequests   *orderedmap.OrderedMap[common.RequestIdType, *common.Request]
	states           map[common.ApplicationIdType]*common.ApplicationState
	withdrawals      map[common.ApplicationIdType]*[]common.Withdrawal
	reports          map[common.RequestIdType]*common.DeanonymizationReport
	updatePayloads   map[common.RequestIdType]*common.UpdatePayload
	eventSubscribers []chan<- interface{}
	stateRoots       map[common.ApplicationIdType][32]byte   // per-app state roots (mirrors contract's applicationStateRoots)
	chainID          *big.Int
	blockNumber      uint64
	codes            map[ethCommon.Address][]byte                   // contract code returned by CodeAt
	triggers         map[common.ApplicationIdType]ethCommon.Address // triggers registered via SubmitDeployRequestWithTrigger
	*testutil.MockFunctions
}

// NewMockClient creates a new mock blockchain client
func NewMockClient() *MockClient {
	return &MockClient{
		requests:        orderedmap.NewOrderedMap[common.RequestIdType, *common.Request](),
		pendingRequests: orderedmap.NewOrderedMap[common.RequestIdType, *common.Request](),
		failedRequests:  orderedmap.NewOrderedMap[common.RequestIdType, *common.Request](),
		states:          make(map[common.ApplicationIdType]*common.ApplicationState),
		withdrawals:     make(map[common.ApplicationIdType]*[]common.Withdrawal),
		reports:         make(map[common.RequestIdType]*common.DeanonymizationReport),
		updatePayloads:  make(map[common.RequestIdType]*common.UpdatePayload),
		stateRoots:      make(map[common.ApplicationIdType][32]byte),
		codes:           make(map[ethCommon.Address][]byte),
		triggers:        make(map[common.ApplicationIdType]ethCommon.Address),
		MockFunctions:   testutil.NewMockFunctions(),
	}
}

func (c *MockClient) ChainID(_ context.Context) (*big.Int, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.chainID == nil {
		return big.NewInt(0), nil
	}
	return new(big.Int).Set(c.chainID), nil
}

// SetChainID sets the mock chain ID returned by ChainID.
func (c *MockClient) SetChainID(id *big.Int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if id == nil {
		c.chainID = nil
		return
	}
	c.chainID = new(big.Int).Set(id)
}

// LatestBlockNumber returns the configured mock block number (default 0).
func (c *MockClient) LatestBlockNumber(_ context.Context) (uint64, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.blockNumber, nil
}

// SetBlockNumber sets the mock block number returned by LatestBlockNumber.
func (c *MockClient) SetBlockNumber(n uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.blockNumber = n
}

// CodeAt returns the code set with SetCode for account (default empty, as for an EOA).
func (c *MockClient) CodeAt(_ context.Context, account ethCommon.Address) ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]byte(nil), c.codes[account]...), nil
}

// SetCode sets the mock contract code returned by CodeAt for account.
func (c *MockClient) SetCode(account ethCommon.Address, code []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.codes[account] = append([]byte(nil), code...)
}

// SendRequestToChain stores a request in the mock pending queue.
func (c *MockClient) SendRequestToChain(ctx context.Context, req *common.Request) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sendRequestToChainLocked(req)
}

// sendRequestToChainLocked is SendRequestToChain for callers that hold c.mu.
func (c *MockClient) sendRequestToChainLocked(req *common.Request) error {
	// Generate a request ID if not provided
	emptyRequestId := common.RequestIdType{}
	if req.RequestID == emptyRequestId {
		id := testutil.GenerateRandomRequestID()
		req.RequestID = id
	}

	// Set timestamp if not provided
	if req.Timestamp == nil {
		req.Timestamp = common.ToBig(new(big.Int).SetInt64(time.Now().Unix()))
	}

	if req.RequestType == common.Deploy && req.ApplicationID == 0 {
		// Generate a new application ID for deploy requests without an application ID
		applicationId := common.NewApplicationId(uint64(req.RequestID[0])<<56 | uint64(req.RequestID[1])<<48 | uint64(req.RequestID[2])<<40 | uint64(req.RequestID[3])<<32 | uint64(req.RequestID[4])<<24 | uint64(req.RequestID[5])<<16 | uint64(req.RequestID[6])<<8 | uint64(req.RequestID[7]))
		req.ApplicationID = applicationId
	}


	// Store the request
	c.requests.Set(req.RequestID, req)
	c.pendingRequests.Set(req.RequestID, req)

	return nil
}

// SubmitRequest submits a request to the blockchain according to the official interface
func (c *MockClient) SubmitRequest(ctx context.Context, protocolVersion uint8, applicationId common.ApplicationIdType, requestType common.RequestType, payload []byte, tokenAddress ethCommon.Address, assetAmount *big.Int, maxFeeValue *big.Int) (common.RequestIdType, uint64, error) {

	//prepare request
	req := &common.Request{
		ProtocolVersion: protocolVersion,
		ApplicationID:   applicationId,
		RequestType:     requestType,
		Payload:         payload,
		TokenAddress:    tokenAddress,
		AssetAmount:     common.ToBig(assetAmount),
		MaxFeeValue:     common.ToBig(maxFeeValue),
	}

	err := c.SendRequestToChain(ctx, req)
	if err != nil {
		return common.RequestIdType{}, 0, fmt.Errorf("failed to send request: %w", err)
	}

	return req.RequestID, 0, nil
}

// SubmitDeployRequest submits a deploy request to the blockchain according to the official interface
func (c *MockClient) SubmitDeployRequest(ctx context.Context, protocolVersion uint8, payload []byte, maxFeeValue *big.Int) (common.ApplicationIdType, common.RequestIdType, uint64, error) {

	req := newMockDeployRequest(protocolVersion, payload, maxFeeValue)

	err := c.SendRequestToChain(ctx, req)
	if err != nil {
		return common.ApplicationIdType(0), common.RequestIdType{}, 0, fmt.Errorf("failed to send request: %w", err)
	}


	return req.ApplicationID, req.RequestID, 0, nil
}

// SubmitDeployRequestWithTrigger submits a deploy request like SubmitDeployRequest and records
// trigger for the new application (see GetTriggerContract). Like the contract, it rejects a
// trigger with no code (see SetCode) or one already registered, without queuing the deploy.
// The check, the queuing and the registration happen under one lock, as in a single transaction.
func (c *MockClient) SubmitDeployRequestWithTrigger(_ context.Context, protocolVersion uint8, payload []byte, trigger ethCommon.Address, maxFeeValue *big.Int) (common.ApplicationIdType, common.RequestIdType, uint64, error) {
	req := newMockDeployRequest(protocolVersion, payload, maxFeeValue)

	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.checkTriggerLocked(trigger); err != nil {
		return common.ApplicationIdType(0), common.RequestIdType{}, 0, err
	}
	if err := c.sendRequestToChainLocked(req); err != nil {
		return common.ApplicationIdType(0), common.RequestIdType{}, 0, fmt.Errorf("failed to send request: %w", err)
	}
	if trigger != (ethCommon.Address{}) {
		c.triggers[req.ApplicationID] = trigger
	}
	return req.ApplicationID, req.RequestID, 0, nil
}

// newMockDeployRequest builds the deploy request queued by SubmitDeployRequest*.
func newMockDeployRequest(protocolVersion uint8, payload []byte, maxFeeValue *big.Int) *common.Request {
	return &common.Request{
		ProtocolVersion: protocolVersion,
		RequestType:     common.Deploy,
		Payload:         payload,
		TokenAddress:    velacommon.ETH_TOKEN,
		AssetAmount:     common.ToBig(big.NewInt(0)),
		MaxFeeValue:     common.ToBig(maxFeeValue),
	}
}

// checkTriggerLocked mirrors the contract's trigger checks, with the same error text as
// BlockChainClient; the zero address means no trigger. The caller holds c.mu.
func (c *MockClient) checkTriggerLocked(trigger ethCommon.Address) error {
	if trigger == (ethCommon.Address{}) {
		return nil
	}
	for _, registered := range c.triggers {
		if registered == trigger {
			return mockRevertError(&processorendpoint.ProcessorEndpointTriggerAlreadyRegistered{})
		}
	}
	if len(c.codes[trigger]) == 0 {
		return mockRevertError(&processorendpoint.ProcessorEndpointTriggerCannotBeEOA{})
	}
	return nil
}

// mockRevertError formats a ProcessorEndpoint revert as BlockChainClient.UnpackProcessorEndpointError does.
func mockRevertError(revert any) error {
	return fmt.Errorf("failed to submit transaction: contract revert: %T", revert)
}

// GetTriggerContract returns the trigger recorded for applicationId (zero address if none).
func (c *MockClient) GetTriggerContract(applicationId common.ApplicationIdType) ethCommon.Address {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.triggers[applicationId]
}

// GetPendingRequests gets pending requests from the blockchain
func (c *MockClient) GetPendingRequests(ctx context.Context) ([]*common.Request, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	requests := make([]*common.Request, 0, c.pendingRequests.Len())
	for req := range c.pendingRequests.Values() {
		requests = append(requests, req)
	}

	return requests, nil
}

// GetPendingRequestsWithStateRoot returns up to maxCount pending requests for a single
// application (the one at the queue head), together with its applicationId and state
// root. A batch is scoped to one application, so only the head application's requests
// are returned, in queue order.
func (c *MockClient) GetPendingRequestsWithStateRoot(ctx context.Context, maxCount uint64) (common.ApplicationIdType, []*common.Request, [32]byte, error) {
	if f, ok := c.GetMockedFunc("GetPendingRequestsWithStateRoot"); ok {
		return f.(func(context.Context, uint64) (common.ApplicationIdType, []*common.Request, [32]byte, error))(ctx, maxCount)
	}

	c.mu.RLock()
	defer c.mu.RUnlock()

	if maxCount == 0 || c.pendingRequests.Len() == 0 {
		return 0, nil, [32]byte{}, nil
	}

	appID := c.pendingRequests.Front().Value.ApplicationID
	requests := make([]*common.Request, 0, maxCount)
	for req := range c.pendingRequests.Values() {
		if req.ApplicationID != appID {
			continue
		}
		requests = append(requests, req)
		if uint64(len(requests)) == maxCount {
			break
		}
	}

	return appID, requests, c.stateRoots[appID], nil
}


func (c *MockClient) GetCompletedRequests() []*common.Request {
	c.mu.RLock()
	defer c.mu.RUnlock()

	completed := make([]*common.Request, 0)
	for id, req := range c.requests.AllFromFront() {
		if !c.pendingRequests.Has(id) {
			completed = append(completed, req)
		}
	}
	return completed
}

func (c *MockClient) GetFailedRequests() []*common.Request {
	c.mu.RLock()
	defer c.mu.RUnlock()

	failed := make([]*common.Request, 0)
	for req := range c.failedRequests.Values() {
		failed = append(failed, req)
	}
	return failed
}

func (c *MockClient) WaitForRequestCompletion(requestID common.RequestIdType, timeout time.Duration) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	timeoutCh := time.After(timeout)

	for {
		select {
		case <-ticker.C:
			c.mu.RLock()
			exists := c.pendingRequests.Has(requestID)
			failed := c.failedRequests.Has(requestID)
			c.mu.RUnlock()
			if failed {
				return fmt.Errorf("request %s has failed", requestID)
			}
			if !exists {
				return nil // Request completed
			}
		case <-timeoutCh:
			return fmt.Errorf("timeout waiting for request %s to complete", requestID)
		}
	}
}

// SubmitStateUpdate submits a state update to the blockchain
func (c *MockClient) SubmitStateUpdate(ctx context.Context, update *common.UpdatePayload) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if f, ok := c.GetMockedFunc("SubmitStateUpdate"); ok {
		return f.(func(context.Context, *common.UpdatePayload) error)(ctx, update)
	}
	// Complete the request if it exists
	if !c.pendingRequests.Has(update.RequestID) {
		return fmt.Errorf("request not found: %s", update.RequestID)
	}
	c.pendingRequests.Delete(update.RequestID)

	if update.ErrorCode != 0 {
		// Mark as failed if there's an error code
		req, _ := c.requests.Get(update.RequestID)
		c.failedRequests.Set(update.RequestID, req)
		return nil
	}

	// Store update payload for separate verification by test suite
	c.updatePayloads[update.RequestID] = update

	// Update state
	c.states[update.ApplicationID] = &common.ApplicationState{
		ApplicationID:  update.ApplicationID,
		StateRoot:      update.NewStateRoot,
		EncryptedState: nil, // State is stored separately in the data layer
	}

	c.stateRoots[update.ApplicationID] = update.NewStateRoot

	// Emit events
	c.emitEvents(update.Events)

	// Store withdrawals, in real implementation this would be events or some other mechanism
	if len(update.Withdrawals) > 0 {
		withdrawals, exists := c.withdrawals[update.ApplicationID]
		if !exists {
			withdrawals = &[]common.Withdrawal{}
			c.withdrawals[update.ApplicationID] = withdrawals
		}
		*withdrawals = append(*withdrawals, update.Withdrawals...)
	}

	return nil
}

// SubmitBatchStateUpdate applies a batch of per-request update payloads atomically,
// mirroring the all-or-nothing semantics of the contract's batchStateUpdate(): every
// entry must correspond to a pending request before any mutation happens. The mock
// does not verify signatures; the batch signature is attached to the first (unsigned)
// payload for record-keeping. Per-entry effects (completion, failure marking, events,
// withdrawals) happen in the loop, but the application state root is written once at
// the end to the final entry's NewStateRoot — matching the contract's single storage
// write. The executor chains the root through the batch, so the last entry's
// NewStateRoot is the final root whether or not that entry was a soft failure.
func (c *MockClient) SubmitBatchStateUpdate(ctx context.Context, updates []*common.UpdatePayload, batchSignature []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if f, ok := c.GetMockedFunc("SubmitBatchStateUpdate"); ok {
		return f.(func(context.Context, []*common.UpdatePayload, []byte) error)(ctx, updates, batchSignature)
	}

	if len(updates) == 0 {
		return nil
	}

	// Atomic precondition: every entry must map to a pending request.
	for _, update := range updates {
		if !c.pendingRequests.Has(update.RequestID) {
			return fmt.Errorf("request not found: %s", update.RequestID)
		}
	}

	for i, update := range updates {
		if i == 0 && update.Signature == nil {
			update.Signature = batchSignature
		}
		c.pendingRequests.Delete(update.RequestID)

		if update.ErrorCode != 0 {
			// Soft failure: mark failed, state unchanged (prevStateRoot == newStateRoot).
			req, _ := c.requests.Get(update.RequestID)
			c.failedRequests.Set(update.RequestID, req)
			continue
		}

		c.updatePayloads[update.RequestID] = update

		c.emitEvents(update.Events)

		if len(update.Withdrawals) > 0 {
			withdrawals, exists := c.withdrawals[update.ApplicationID]
			if !exists {
				withdrawals = &[]common.Withdrawal{}
				c.withdrawals[update.ApplicationID] = withdrawals
			}
			*withdrawals = append(*withdrawals, update.Withdrawals...)
		}
	}

	// Single state-root write at the end of the batch, to the final entry's root.
	final := updates[len(updates)-1]
	c.states[final.ApplicationID] = &common.ApplicationState{
		ApplicationID:  final.ApplicationID,
		StateRoot:      final.NewStateRoot,
		EncryptedState: nil, // State is stored separately in the data layer
	}
	c.stateRoots[final.ApplicationID] = final.NewStateRoot

	return nil
}

// GetRequestUpdatePayload gets the update payload for a request
func (c *MockClient) GetRequestUpdatePayload(ctx context.Context, requestID common.RequestIdType) (*common.UpdatePayload, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	update, exists := c.updatePayloads[requestID]
	if !exists {
		return nil, fmt.Errorf("update payload not found for request: %s", requestID)
	}
	return update, nil
}

// GetApplicationState gets the state of an application
func (c *MockClient) GetApplicationState(ctx context.Context, applicationID common.ApplicationIdType) (*common.ApplicationState, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	state, exists := c.states[applicationID]
	if !exists {
		return nil, fmt.Errorf("application state not found: %d", applicationID)
	}

	return state, nil
}

// SubscribeToEvents subscribes to events from the blockchain
func (c *MockClient) SubscribeToEvents(ctx context.Context, eventCh chan<- interface{}) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.eventSubscribers = append(c.eventSubscribers, eventCh)

	// Start a goroutine to close the channel when the context is done
	// not sure if this is needed before real testing, learning purposes
	go func() {
		<-ctx.Done()
		c.mu.Lock()
		defer c.mu.Unlock()

		for i, ch := range c.eventSubscribers {
			if ch == eventCh {
				c.eventSubscribers = append(c.eventSubscribers[:i], c.eventSubscribers[i+1:]...)
				break
			}
		}
	}()

	return nil
}

// GetWithdrawals gets withdrawal requests for an application
func (c *MockClient) GetWithdrawals(ctx context.Context, applicationID common.ApplicationIdType) (*[]common.Withdrawal, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	withdrawals, exists := c.withdrawals[applicationID]
	if !exists {
		return nil, fmt.Errorf("withdrawals not found for application: %d", applicationID)
	}

	return withdrawals, nil
}

// GetDeanonymizationReport gets a deanonymization report
func (c *MockClient) GetDeanonymizationReport(ctx context.Context, reportID common.RequestIdType) (*common.DeanonymizationReport, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	report, exists := c.reports[reportID]
	if !exists {
		return nil, fmt.Errorf("deanonymization report not found: %s", reportID)
	}

	return report, nil
}

func (c *MockClient) GetPendingClaims(_ context.Context, _ ethCommon.Address, _ ethCommon.Address) (*big.Int, error) {
	return big.NewInt(0), nil
}

func (c *MockClient) Claim(_ context.Context, _ ethCommon.Address, _ ethCommon.Address) error {
	return nil
}

func (c *MockClient) GetTeePublicKey(ctx context.Context) (*cryptotypes.PublicKeyP521, error) {
	key, err := crypto.GeneratePrivateKeyP521()
	return key.PublicKey(), err
}

// Close closes the blockchain client
func (c *MockClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if f, ok := c.GetMockedFunc("Close"); ok {
		return f.(func() error)()
	}
	// Close all event subscribers
	c.eventSubscribers = nil

	return nil
}

// Connect connects to the blockchain. The mock always succeeds unless overridden.
func (c *MockClient) Connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f, ok := c.GetMockedFunc("Connect"); ok {
		return f.(func(context.Context) error)(ctx)
	}

	return nil
}

// IsConnected returns true by default. Override via MockFunc("IsConnected", func() bool { ... }).
func (c *MockClient) IsConnected() bool {
	if f, ok := c.GetMockedFunc("IsConnected"); ok {
		return f.(func() bool)()
	}
	return true
}

func (c *MockClient) ClearAllData() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.requests = orderedmap.NewOrderedMap[common.RequestIdType, *common.Request]()
	c.pendingRequests = orderedmap.NewOrderedMap[common.RequestIdType, *common.Request]()
	c.states = make(map[common.ApplicationIdType]*common.ApplicationState)
	c.withdrawals = make(map[common.ApplicationIdType]*[]common.Withdrawal)
	c.reports = make(map[common.RequestIdType]*common.DeanonymizationReport)
	c.failedRequests = orderedmap.NewOrderedMap[common.RequestIdType, *common.Request]()
	c.updatePayloads = make(map[common.RequestIdType]*common.UpdatePayload)
	c.stateRoots = make(map[common.ApplicationIdType][32]byte)
	c.MockedFunctions = make(map[string]interface{})
}

// emitEvent emits an event to all subscribers
func (c *MockClient) emitEvents(events []common.Event) {
	for _, event := range events {
		for _, ch := range c.eventSubscribers {
			select {
			case ch <- event:
			default:
				// Skip if the channel is full
			}
		}
	}
}
