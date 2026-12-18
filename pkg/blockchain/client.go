package blockchain

import (
	"context"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi/bind/v2"
	ethCommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	velacommon "github.com/HorizenOfficial/vela-common-go/common"
	"github.com/HorizenOfficial/vela/pkg/blockchain/contracts/processorendpoint"
	"github.com/HorizenOfficial/vela/pkg/blockchain/contracts/tee"
	"github.com/HorizenOfficial/vela/pkg/common"
	cryptotypes "github.com/HorizenOfficial/vela/pkg/common/crypto"
	"github.com/HorizenOfficial/vela/pkg/crypto"
	"github.com/HorizenOfficial/vela/pkg/logger"
)

//go:generate mkdir -p ../../contract_abis
//go:generate mkdir -p ./contracts/processorendpoint
//go:generate solc --via-ir --optimize --combined-json abi,bin ../../contracts/contracts/ProcessorEndpoint.sol --base-path ../.. --include-path ../../contracts/node_modules --pretty-json -o ../../contract_abis/ProcessorEndpointAbi --overwrite
//go:generate sh -c "jq --indent 2 '.contracts[\"contracts/contracts/ProcessorEndpoint.sol:ProcessorEndpoint\"].abi' ../../contract_abis/ProcessorEndpointAbi/combined.json > ../../subgraphs/hcce/abis/ProcessorEndpoint.json"
//go:generate sh -c "jq -r '.contracts[\"contracts/contracts/ProcessorEndpoint.sol:ProcessorEndpoint\"].abi' ../../contract_abis/ProcessorEndpointAbi/combined.json > ../../contract_abis/ProcessorEndpointAbi/ProcessorEndpoint.abi"
//go:generate sh -c "jq -r '.contracts[\"contracts/contracts/ProcessorEndpoint.sol:ProcessorEndpoint\"].bin' ../../contract_abis/ProcessorEndpointAbi/combined.json > ../../contract_abis/ProcessorEndpointAbi/ProcessorEndpoint.bin"
//go:generate abigen --v2 --abi ../../contract_abis/ProcessorEndpointAbi/ProcessorEndpoint.abi --bin ../../contract_abis/ProcessorEndpointAbi/ProcessorEndpoint.bin --pkg processorendpoint --type ProcessorEndpoint --out ./contracts/processorendpoint/ProcessorEndpoint.go
// ProcessorEndpointExtension hosts code moved out of ProcessorEndpoint to stay under EIP-170 and
// is reached by delegatecall. Bindings are only needed to deploy it (its address is a
// ProcessorEndpoint constructor argument); calls always go to the endpoint's ABI above.
//go:generate mkdir -p ./contracts/processorendpointextension
//go:generate solc --via-ir --optimize --combined-json abi,bin ../../contracts/contracts/ProcessorEndpointExtension.sol --base-path ../.. --include-path ../../contracts/node_modules --pretty-json -o ../../contract_abis/ProcessorEndpointExtensionAbi --overwrite
//go:generate sh -c "jq -r '.contracts[\"contracts/contracts/ProcessorEndpointExtension.sol:ProcessorEndpointExtension\"].abi' ../../contract_abis/ProcessorEndpointExtensionAbi/combined.json > ../../contract_abis/ProcessorEndpointExtensionAbi/ProcessorEndpointExtension.abi"
//go:generate sh -c "jq -r '.contracts[\"contracts/contracts/ProcessorEndpointExtension.sol:ProcessorEndpointExtension\"].bin' ../../contract_abis/ProcessorEndpointExtensionAbi/combined.json > ../../contract_abis/ProcessorEndpointExtensionAbi/ProcessorEndpointExtension.bin"
//go:generate abigen --v2 --abi ../../contract_abis/ProcessorEndpointExtensionAbi/ProcessorEndpointExtension.abi --bin ../../contract_abis/ProcessorEndpointExtensionAbi/ProcessorEndpointExtension.bin --pkg processorendpointextension --type ProcessorEndpointExtension --out ./contracts/processorendpointextension/ProcessorEndpointExtension.go
// TeeAuthenticator isolates its own .abi + .bin (like MockERC20/TestTrigger in client_test.go)
// rather than using --combined-json: being UUPS-upgradeable, it transitively imports
// OpenZeppelin's utils/Errors.sol library. With --combined-json, abigen also binds that library
// as a Go type named Errors, whose generated UnpackError method uses a receiver named "errors" —
// which shadows the imported "errors" package and fails to compile. Passing solc's per-contract
// .abi + .bin isolates TeeAuthenticator's own interface, so the Errors library is never bound.
//go:generate mkdir -p ./contracts/tee
//go:generate solc --via-ir --optimize --combined-json abi,bin ../../contracts/contracts/TeeAuthenticator.sol --base-path ../.. --include-path ../../contracts/node_modules --pretty-json -o ../../contract_abis/TeeAuthenticatorAbi --overwrite
//go:generate sh -c "jq -r '.contracts[\"contracts/contracts/TeeAuthenticator.sol:TeeAuthenticator\"].abi' ../../contract_abis/TeeAuthenticatorAbi/combined.json > ../../contract_abis/TeeAuthenticatorAbi/TeeAuthenticator.abi"
//go:generate sh -c "jq -r '.contracts[\"contracts/contracts/TeeAuthenticator.sol:TeeAuthenticator\"].bin' ../../contract_abis/TeeAuthenticatorAbi/combined.json > ../../contract_abis/TeeAuthenticatorAbi/TeeAuthenticator.bin"
//go:generate abigen --v2 --abi ../../contract_abis/TeeAuthenticatorAbi/TeeAuthenticator.abi --bin ../../contract_abis/TeeAuthenticatorAbi/TeeAuthenticator.bin --pkg tee --type TeeAuthenticator --out ./contracts/tee/TeeAuthenticator.go
//go:generate mkdir -p ./contracts/tokenallowlist
//go:generate solc --via-ir --optimize --combined-json abi,bin ../../contracts/contracts/TokenAllowlist.sol --base-path ../.. --include-path ../../contracts/node_modules --pretty-json -o ../../contract_abis/TokenAllowlistAbi --overwrite
//go:generate sh -c "jq -r '.contracts[\"contracts/contracts/TokenAllowlist.sol:TokenAllowlist\"].abi' ../../contract_abis/TokenAllowlistAbi/combined.json > ../../contract_abis/TokenAllowlistAbi/TokenAllowlist.abi"
//go:generate sh -c "jq -r '.contracts[\"contracts/contracts/TokenAllowlist.sol:TokenAllowlist\"].bin' ../../contract_abis/TokenAllowlistAbi/combined.json > ../../contract_abis/TokenAllowlistAbi/TokenAllowlist.bin"
//go:generate abigen --v2 --abi ../../contract_abis/TokenAllowlistAbi/TokenAllowlist.abi --bin ../../contract_abis/TokenAllowlistAbi/TokenAllowlist.bin --pkg tokenallowlist --type TokenAllowlist --out ./contracts/tokenallowlist/TokenAllowlist.go

type ChainClient interface {
	ethereum.BlockNumberReader
	ethereum.ChainReader
	ethereum.ChainStateReader
	ethereum.ContractCaller
	ethereum.GasEstimator
	ethereum.GasPricer
	ethereum.GasPricer1559
	ethereum.FeeHistoryReader
	ethereum.LogFilterer
	ethereum.PendingStateReader
	ethereum.PendingContractCaller
	ethereum.TransactionReader
	ethereum.TransactionSender
	ethereum.ChainIDReader
}

// defaultConnectTimeout is used when ConnectTimeout is zero.
const defaultConnectTimeout = 10 * time.Second

type BlockChainClient struct {
	mu                     sync.RWMutex
	connected              bool
	processorAddress       ethCommon.Address
	teeAuthAddress         ethCommon.Address
	rpcURL                 string
	connectTimeout         time.Duration
	processorBoundContract *bind.BoundContract
	processorEndpoint      *processorendpoint.ProcessorEndpoint
	teeAuthBoundContract   *bind.BoundContract
	teeAuthEndpoint        *tee.TeeAuthenticator
	client                 ChainClient
	privKey                *cryptotypes.PrivateKeySecp256k1
	account                *bind.TransactOpts
	chainID                *big.Int
	log                    logger.Logger
}

// SetLogger attaches a logger used for instrumentation (e.g. mine-wait
// timing). Must be called before the client is used; nil (the default)
// disables instrumentation logging.
func (c *BlockChainClient) SetLogger(l logger.Logger) {
	c.log = l
}

func NewBlockChainClient(processor ethCommon.Address, teeAuthenticator ethCommon.Address, rpcURL string, key *cryptotypes.PrivateKeySecp256k1) *BlockChainClient {
	return &BlockChainClient{
		processorAddress:  processor,
		teeAuthAddress:    teeAuthenticator,
		rpcURL:            rpcURL,
		processorEndpoint: processorendpoint.NewProcessorEndpoint(),
		teeAuthEndpoint:   tee.NewTeeAuthenticator(),
		privKey:           key,
	}
}

// NewReadOnlyBlockChainClient builds a client configured only for read operations (no signing key required).
func NewReadOnlyBlockChainClient(processor ethCommon.Address, rpcURL string) *BlockChainClient {
	return &BlockChainClient{
		processorAddress:  processor,
		rpcURL:            rpcURL,
		processorEndpoint: processorendpoint.NewProcessorEndpoint(),
	}
}

// SetConnectTimeout overrides the default timeout for the dial and initial
// ChainID RPC call in Connect.
func (c *BlockChainClient) SetConnectTimeout(d time.Duration) error {
	if d <= 0 || d > 5*time.Minute {
		return fmt.Errorf("invalid connect timeout %v: must be greater than 0 and at most 5m", d)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connectTimeout = d
	return nil
}

// IsConnected returns true if the client has successfully connected to the blockchain.
func (c *BlockChainClient) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.connected
}

func (c *BlockChainClient) Connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.connected {
		return nil // already connected, no-op
	}

	// Use a timeout so Connect does not hang indefinitely when the RPC
	// node is unreachable (go-ethereum's HTTP client retries forever
	// with a no-deadline context). The timeout covers both the dial and
	// the initial ChainID RPC call.
	timeout := c.connectTimeout
	if timeout == 0 {
		timeout = defaultConnectTimeout
	}
	connectCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Use DialContext so that the HTTP transport respects context cancellation.
	var err error
	c.client, err = ethclient.DialContext(connectCtx, c.rpcURL)
	if err != nil {
		return fmt.Errorf("cannot connect to chain: %w", err)
	}

	c.processorBoundContract = c.processorEndpoint.Instance(c.client, c.processorAddress)
	if c.teeAuthEndpoint != nil && c.teeAuthAddress != (ethCommon.Address{}) {
		c.teeAuthBoundContract = c.teeAuthEndpoint.Instance(c.client, c.teeAuthAddress)
	}

	chainID, err := c.client.ChainID(connectCtx)
	if err != nil {
		// Clean up so the next Connect() call starts fresh.
		// Close the underlying client if it supports it (ethclient.Client does).
		if closer, ok := c.client.(interface{ Close() }); ok {
			closer.Close()
		}
		c.client = nil
		c.processorBoundContract = nil
		c.teeAuthBoundContract = nil
		return fmt.Errorf("failed to retrieve chain ID: %w", err)
	}

	if c.privKey != nil {
		c.account = bind.NewKeyedTransactor(c.privKey.PrivateKey, chainID)
	}
	c.chainID = chainID

	c.connected = true
	return nil
}

// ChainID returns the connected chain ID.
func (c *BlockChainClient) ChainID(ctx context.Context) (*big.Int, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.connected {
		return nil, fmt.Errorf("client not connected, call Connect first")
	}

	if c.chainID != nil {
		return new(big.Int).Set(c.chainID), nil
	}

	chainID, err := c.client.ChainID(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve chain ID: %w", err)
	}
	return chainID, nil
}

// LatestBlockNumber returns the latest block number from the chain.
func (c *BlockChainClient) LatestBlockNumber(ctx context.Context) (uint64, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.connected {
		return 0, fmt.Errorf("client not connected, call Connect first")
	}
	return c.client.BlockNumber(ctx)
}

// CodeAt returns the contract code at account in the latest block; empty for an EOA or empty account.
func (c *BlockChainClient) CodeAt(ctx context.Context, account ethCommon.Address) ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.connected {
		return nil, fmt.Errorf("client not connected, call Connect first")
	}
	return c.client.CodeAt(ctx, account, nil)
}

func (c *BlockChainClient) UnpackProcessorEndpointError(chainErr error) error {
	if chainErr == nil {
		return nil
	}

	raw, hasRevertErrorData := ethclient.RevertErrorData(chainErr)
	if !hasRevertErrorData || len(raw) == 0 {
		return fmt.Errorf("call returned error: %w", chainErr)
	}
	rawUnpackedErr, unpack_err := c.processorEndpoint.UnpackError(raw)
	if unpack_err != nil {
		return fmt.Errorf("call returned unknown error: %w", chainErr)
	}
	return fmt.Errorf("contract revert: %T", rawUnpackedErr)

}

func (c *BlockChainClient) UnpackProcessorEndpointErrorAndCheckForReorg(chainErr error) error {
	if chainErr == nil {
		return nil
	}

	if strings.Contains(chainErr.Error(), "nonce too low") {
		return ReorgError{causedBy: chainErr}
	}

	unpackedError := c.UnpackProcessorEndpointError(chainErr)

	if strings.Contains(unpackedError.Error(), "ProcessorEndpointInvalidApplicationId") ||
		strings.Contains(unpackedError.Error(), "ProcessorEndpointInvalidStateRoot") ||
		strings.Contains(unpackedError.Error(), "ProcessorEndpointInvalidRequestId") {
		return ReorgError{causedBy: unpackedError}
	}
	return unpackedError

}

// GetPendingRequests gets pending requests from the blockchain
func (c *BlockChainClient) GetPendingRequests(ctx context.Context) ([]*common.Request, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.connected {
		return nil, fmt.Errorf("client not connected, call Connect first")
	}

	listOfRequests, err := bind.Call(c.processorBoundContract,
		&bind.CallOpts{Pending: false},
		c.processorEndpoint.PackGetPendingRequests(),
		c.processorEndpoint.UnpackGetPendingRequests)

	if err != nil {
		return nil, c.UnpackProcessorEndpointErrorAndCheckForReorg(err)
	}

	output := make([]*common.Request, 0, len(listOfRequests))
	for _, request := range listOfRequests {
		output = append(output, toCommonRequest(request))
	}
	return output, nil
}

// toCommonRequest converts a contract PendingRequest struct into the internal request type.
func toCommonRequest(request processorendpoint.StructsPendingRequest) *common.Request {
	return &common.Request{
		ProtocolVersion: request.ProtocolVersion,
		ApplicationID:   processorendpoint.ApplicationIdFromBindingType(request.ApplicationId),
		RequestID:       common.RequestIdType(request.RequestId),
		RequestType:     common.RequestType(request.RequestType),
		Payload:         request.Payload,
		Timestamp:       common.ToBig(request.Timestamp),
		Sender:          request.Sender,
		Facilitator:     request.Facilitator,
		TokenAddress:    request.TokenAddress,
		AssetAmount:     common.ToBig(request.AssetAmount),
		MaxFeeValue:     common.ToBig(request.MaxFeeValue),
	}
}

// GetPendingRequestsWithStateRoot fetches up to maxCount pending requests for the
// application selected by the contract, together with its applicationId and on-chain
// state root. The caller does not choose the application: the contract serves the
// trigger queue head first, then the deploy queue head, then up to maxCount requests
// of the application whose turn it is in the round-robin rotation (see
// docs/design/BATCH_EXECUTION.md section 4.3). An empty request slice means nothing
// is pending.
func (c *BlockChainClient) GetPendingRequestsWithStateRoot(ctx context.Context, maxCount uint64) (common.ApplicationIdType, []*common.Request, [32]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.connected {
		return 0, nil, [32]byte{}, fmt.Errorf("client not connected, call Connect first")
	}

	output, err := bind.Call(c.processorBoundContract,
		&bind.CallOpts{Pending: false},
		c.processorEndpoint.PackGetPendingRequestsWithStateRoot(new(big.Int).SetUint64(maxCount)),
		c.processorEndpoint.UnpackGetPendingRequestsWithStateRoot)

	if err != nil {
		return 0, nil, [32]byte{}, c.UnpackProcessorEndpointErrorAndCheckForReorg(err)
	}

	requests := make([]*common.Request, 0, len(output.Requests))
	for _, request := range output.Requests {
		requests = append(requests, toCommonRequest(request))
	}

	return processorendpoint.ApplicationIdFromBindingType(output.ApplicationId), requests, output.StateRoot, nil
}

// SubmitBatchStateUpdate submits a batch of per-request update payloads together with
// a single batch signature covering all entry hashes, as one batchStateUpdate()
// transaction (see docs/design/BATCH_EXECUTION.md section 3.2).
//
// The payloads are not signed individually: their Signature fields are ignored, because
// the contract verifies one signature over the concatenated entry hashes instead. All
// entries must belong to the same application — batchStateUpdate() takes the
// applicationId once, dequeues from that application's queue only, and the manager only
// ever batches one application's requests.
//
// The whole batch is atomic on-chain: if any entry is rejected the transaction reverts
// and nothing was applied, so the caller retries the batch rather than reconciling a
// partial result.
func (c *BlockChainClient) SubmitBatchStateUpdate(ctx context.Context, updates []*common.UpdatePayload, batchSignature []byte) error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.connected {
		return fmt.Errorf("client not connected, call Connect first")
	}
	if c.account == nil {
		return fmt.Errorf("client not configured for signing transactions")
	}
	if len(updates) == 0 {
		return fmt.Errorf("SubmitBatchStateUpdate called with an empty batch")
	}

	applicationId := updates[0].ApplicationID
	entries := make([]processorendpoint.StructsBatchEntry, len(updates))
	for i, update := range updates {
		// Caught here rather than on-chain: the contract would reject the mismatched entry with
		// InvalidApplicationId after the caller has paid for the whole batch's calldata and
		// signature verification.
		if update.ApplicationID != applicationId {
			return fmt.Errorf("batch entry %d is for application %d, not %d: batchStateUpdate applies to a single application", i, update.ApplicationID, applicationId)
		}
		entries[i] = processorendpoint.StructsBatchEntry{
			PrevStateRoot:      update.PrevStateRoot,
			NewStateRoot:       update.NewStateRoot,
			ProcessedRequestId: update.RequestID,
			UserEvents:         toUserEventData(update),
			AppEvents:          toAppEventData(update),
			WithdrawalRequests: toWithdrawalRequests(update),
			Refund:             update.RefundAmount.ToInt(),
			ApplicationFees:    update.ApplicationFee.ToInt(),
			ErrorCode:          update.ErrorCode,
			ErrorMsg:           update.ErrorMsg,
		}
	}

	params := c.processorEndpoint.PackBatchStateUpdate(
		processorendpoint.ApplicationIdToBindingType(applicationId),
		entries,
		batchSignature,
	)

	return c.sendTxAndWaitMined(ctx, params)
}

// transactOpts returns a per-call copy of the signing account with msg.value set. Submits
// run under the read lock, so they must never write the shared c.account.
func (c *BlockChainClient) transactOpts(value *big.Int) *bind.TransactOpts {
	opts := *c.account
	opts.Value = value
	return &opts
}

func (c *BlockChainClient) sendTxAndWaitMined(ctx context.Context, data []byte) error {
	if c.account == nil {
		return fmt.Errorf("client not configured for signing transactions")
	}

	tx, err := bind.Transact(c.processorBoundContract, c.transactOpts(nil), data)
	if err != nil {
		return c.UnpackProcessorEndpointErrorAndCheckForReorg(err)
	}

	// wait for transaction inclusion
	mineWaitStart := time.Now()
	receipt, err := bind.WaitMined(ctx, c.client, tx.Hash())
	if err != nil {
		return fmt.Errorf("error waiting for tx inclusion: %w", err)
	}
	if c.log != nil {
		c.log.Info("BlockChainClient: tx %s mined: mine_wait_ms=%d", tx.Hash().Hex(), time.Since(mineWaitStart).Milliseconds())
	}

	if receipt.Status != 1 {
		return fmt.Errorf("transaction failed")
	}
	return nil
}

// SubmitRequest submits a request to the ProcessorEndpoint smart contract using a common.Request.
func (c *BlockChainClient) SubmitRequest(ctx context.Context, protocolVersion uint8, applicationId common.ApplicationIdType, requestType common.RequestType, payload []byte, tokenAddress ethCommon.Address, assetAmount *big.Int, maxFeeValue *big.Int) (common.RequestIdType, uint64, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.connected {
		return common.RequestIdType{}, 0, fmt.Errorf("client not connected, call Connect first")
	}
	if c.account == nil {
		return common.RequestIdType{}, 0, fmt.Errorf("client not configured for signing transactions")
	}

	reqType := uint8(requestType)

	// Pack the transaction data using the generated binding
	data := c.processorEndpoint.PackSubmitRequest(protocolVersion, processorendpoint.ApplicationIdToBindingType(applicationId), reqType, payload, tokenAddress, assetAmount, maxFeeValue)
	// Set the value for the transaction (msg.value).
	// For ETH requests: msg.value = assetAmount + maxFeeValue (carries both business asset and fee).
	// For ERC-20 requests: msg.value = maxFeeValue only (business asset arrives via transferFrom).
	value := new(big.Int).Set(maxFeeValue)
	if tokenAddress == velacommon.ETH_TOKEN {
		value.Add(value, assetAmount)
	}

	// Send the transaction
	tx, err := bind.Transact(c.processorBoundContract, c.transactOpts(value), data)
	if err != nil {
		return common.RequestIdType{}, 0, fmt.Errorf("failed to submit transaction: %w", c.UnpackProcessorEndpointError(err))
	}

	// Wait for transaction to be mined
	receipt, err := bind.WaitMined(ctx, c.client, tx.Hash())
	if err != nil {
		return common.RequestIdType{}, 0, fmt.Errorf("error waiting for tx inclusion: %w", err)
	}
	if receipt.Status != 1 {
		return common.RequestIdType{}, 0, fmt.Errorf("transaction failed")
	}

	// Parse the returned requestId from the transaction receipt logs
	for _, vLog := range receipt.Logs {
		event, err := c.processorEndpoint.UnpackRequestSubmittedEvent(vLog)
		if err == nil {
			return event.RequestId, receipt.BlockNumber.Uint64(), nil
		}
	}

	return common.RequestIdType{}, 0, fmt.Errorf("requestId not found in logs")
}

// SubmitDeployRequest submits a deploy request to the ProcessorEndpoint smart contract.
func (c *BlockChainClient) SubmitDeployRequest(ctx context.Context, protocolVersion uint8, payload []byte, maxFeeValue *big.Int) (common.ApplicationIdType, common.RequestIdType, uint64, error) {
	return c.submitDeploy(ctx, c.processorEndpoint.PackSubmitDeployRequest(protocolVersion, payload), maxFeeValue)
}

// SubmitDeployRequestWithTrigger submits a deploy request that also registers trigger
// as the new application's trigger contract.
func (c *BlockChainClient) SubmitDeployRequestWithTrigger(ctx context.Context, protocolVersion uint8, payload []byte, trigger ethCommon.Address, maxFeeValue *big.Int) (common.ApplicationIdType, common.RequestIdType, uint64, error) {
	return c.submitDeploy(ctx, c.processorEndpoint.PackSubmitDeployRequestWithTrigger(protocolVersion, payload, trigger), maxFeeValue)
}

// submitDeploy sends packed deploy calldata with msg.value = maxFeeValue and returns the
// application id, request id and block number from the DeployRequestSubmitted event.
func (c *BlockChainClient) submitDeploy(ctx context.Context, data []byte, maxFeeValue *big.Int) (common.ApplicationIdType, common.RequestIdType, uint64, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.connected {
		return common.ApplicationIdType(0), common.RequestIdType{}, 0, fmt.Errorf("client not connected, call Connect first")
	}
	if c.account == nil {
		return common.ApplicationIdType(0), common.RequestIdType{}, 0, fmt.Errorf("client not configured for signing transactions")
	}
	// Send the transaction (msg.value = maxFeeValue)
	tx, err := bind.Transact(c.processorBoundContract, c.transactOpts(new(big.Int).Set(maxFeeValue)), data)
	if err != nil {
		return common.ApplicationIdType(0), common.RequestIdType{}, 0, fmt.Errorf("failed to submit transaction: %w", c.UnpackProcessorEndpointError(err))
	}

	// Wait for transaction to be mined
	receipt, err := bind.WaitMined(ctx, c.client, tx.Hash())
	if err != nil {
		return common.ApplicationIdType(0), common.RequestIdType{}, 0, fmt.Errorf("error waiting for tx inclusion: %w", err)
	}
	if receipt.Status != 1 {
		return common.ApplicationIdType(0), common.RequestIdType{}, 0, fmt.Errorf("transaction failed")
	}

	// Parse the returned requestId and applicationId from the transaction receipt logs
	for _, vLog := range receipt.Logs {
		event, err := c.processorEndpoint.UnpackDeployRequestSubmittedEvent(vLog)
		if err == nil {
			return common.NewApplicationId(event.ApplicationId), event.RequestId, receipt.BlockNumber.Uint64(), nil
		}
	}

	return common.ApplicationIdType(0), common.RequestIdType{}, 0, fmt.Errorf("requestId not found in logs")
}

func (c *BlockChainClient) SubmitStateUpdate(ctx context.Context, update *common.UpdatePayload) error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.connected {
		return fmt.Errorf("client not connected, call Connect first")
	}
	if c.account == nil {
		return fmt.Errorf("client not configured for signing transactions")
	}

	params := c.processorEndpoint.PackStateUpdate(
		processorendpoint.ApplicationIdToBindingType(update.ApplicationID),
		update.PrevStateRoot,
		update.NewStateRoot,
		update.RequestID,
		toUserEventData(update),
		toAppEventData(update),
		toWithdrawalRequests(update),
		update.RefundAmount.ToInt(),
		update.ApplicationFee.ToInt(),
		update.ErrorCode,
		update.ErrorMsg,
		update.Signature,
	)

	return c.sendTxAndWaitMined(ctx, params)

}

// toUserEventData packs an update's encrypted user events into the contract's EventData shape.
func toUserEventData(update *common.UpdatePayload) processorendpoint.StructsEventData {
	events := make([][]byte, len(update.Events))
	subTypes := make([][32]byte, len(update.Events))
	for i, event := range update.Events {
		events[i] = event.EncryptedData
		subTypes[i] = event.EventSubType
	}
	return processorendpoint.StructsEventData{Events: events, SubTypes: subTypes}
}

// toAppEventData packs an update's application-level (non-encrypted) events into the contract's
// EventData shape.
func toAppEventData(update *common.UpdatePayload) processorendpoint.StructsEventData {
	events := make([][]byte, len(update.AppEvents))
	subTypes := make([][32]byte, len(update.AppEvents))
	for i, appEvent := range update.AppEvents {
		events[i] = appEvent.Data
		subTypes[i] = appEvent.EventSubType
	}
	return processorendpoint.StructsEventData{Events: events, SubTypes: subTypes}
}

// toWithdrawalRequests packs an update's withdrawals into the contract's WithdrawalRequest shape.
func toWithdrawalRequests(update *common.UpdatePayload) []processorendpoint.StructsWithdrawalRequest {
	withdrawals := make([]processorendpoint.StructsWithdrawalRequest, len(update.Withdrawals))
	for i, withdrawal := range update.Withdrawals {
		withdrawals[i] = processorendpoint.StructsWithdrawalRequest{
			TokenAddress: withdrawal.TokenAddress,
			Receiver:     withdrawal.DestinationAddress,
			Amount:       withdrawal.Amount.ToInt(),
		}
	}
	return withdrawals
}

// Close closes the blockchain client
func (c *BlockChainClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.client = nil
	c.processorBoundContract = nil
	c.account = nil

	c.connected = false
	return nil
}

// GetPendingPayments returns the pending payment balance for the given address.
func (c *BlockChainClient) GetPendingClaims(ctx context.Context, tokenAddress ethCommon.Address, addr ethCommon.Address) (*big.Int, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.connected {
		return nil, fmt.Errorf("client not connected, call Connect first")
	}

	amount, err := bind.Call(c.processorBoundContract,
		&bind.CallOpts{Pending: false},
		c.processorEndpoint.PackPendingClaims(tokenAddress, addr),
		c.processorEndpoint.UnpackPendingClaims)
	if err != nil {
		return nil, fmt.Errorf("cannot retrieve pending claims: %w", err)
	}
	return amount, nil
}

// Claim calls claim on the ProcessorEndpoint contract for the given token and payee.
func (c *BlockChainClient) Claim(ctx context.Context, tokenAddress ethCommon.Address, payee ethCommon.Address) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.account == nil {
		return fmt.Errorf("client not configured for signing transactions")
	}
	if !c.connected {
		return fmt.Errorf("client not connected, call Connect first")
	}

	return c.sendTxAndWaitMined(ctx, c.processorEndpoint.PackClaim(tokenAddress, payee))
}

func (c *BlockChainClient) GetTeePublicKey(ctx context.Context) (*cryptotypes.PublicKeyP521, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.connected {
		return nil, fmt.Errorf("client not connected, call Connect first")
	}
	if c.teeAuthBoundContract == nil || c.teeAuthEndpoint == nil {
		return nil, fmt.Errorf("tee authenticator contract not configured")
	}

	pubSecp521r1, err := bind.Call(c.teeAuthBoundContract,
		&bind.CallOpts{Pending: false},
		c.teeAuthEndpoint.PackGetPubSecp521r1(),
		c.teeAuthEndpoint.UnpackGetPubSecp521r1)
	if err != nil {
		return nil, fmt.Errorf("cannot retrieve pubSecp521r1: %w", err)
	}
	return crypto.ImportPublicKeyP521FromHex(hex.EncodeToString(pubSecp521r1))
}
