package executor

import (
	"context"
	"math/big"
	"testing"

	"github.com/HorizenOfficial/vela/pkg/common"
	"github.com/HorizenOfficial/vela/pkg/common/apperrors"
	"github.com/HorizenOfficial/vela/pkg/crypto"
	ethCommon "github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
)

// invalidFuelRuntime is MockRuntime with the fuel of one entry point replaced.
// It stands in for a runtime that lets a guest's invalid fuel through: before
// the fix, a guest result with "fuel":null or no fuel field came back as a nil
// *big.Int, and the executor panicked in the fee computation.
type invalidFuelRuntime struct {
	MockRuntime
	deployFuel  *big.Int
	depositFuel *big.Int
	processFuel *big.Int
	override    string // "deploy", "deposit" or "process"
}

func (r *invalidFuelRuntime) Deploy(ctx context.Context, appID common.ApplicationIdType, constructorParams []byte, wasm []byte) ([]byte, *big.Int, error) {
	state, fuel, err := r.MockRuntime.Deploy(ctx, appID, constructorParams, wasm)
	if r.override == "deploy" {
		fuel = r.deployFuel
	}
	return state, fuel, err
}

func (r *invalidFuelRuntime) Deposit(ctx context.Context, appId common.ApplicationIdType, sender ethCommon.Address, tokenAddress ethCommon.Address, depositAmount *big.Int, state []byte, wasm []byte) ([]byte, []common.PlainEvent, []common.AppEvent, *big.Int, *apperrors.RequestFailure) {
	newState, events, appEvents, fuel, failure := r.MockRuntime.Deposit(ctx, appId, sender, tokenAddress, depositAmount, state, wasm)
	if r.override == "deposit" {
		fuel = r.depositFuel
	}
	return newState, events, appEvents, fuel, failure
}

func (r *invalidFuelRuntime) ProcessRequest(ctx context.Context, appId common.ApplicationIdType, sender ethCommon.Address, requestType common.RequestType, payload []byte, state []byte, wasm []byte) ([]byte, []common.PlainEvent, []common.AppEvent, []common.Withdrawal, []byte, *big.Int, *apperrors.RequestFailure) {
	newState, events, appEvents, withdrawals, report, fuel, failure := r.MockRuntime.ProcessRequest(ctx, appId, sender, requestType, payload, state, wasm)
	if r.override == "process" {
		fuel = r.processFuel
	}
	return newState, events, appEvents, withdrawals, report, fuel, failure
}

var invalidFuels = map[string]*big.Int{
	"nil":      nil,
	"negative": big.NewInt(-100),
}

// TestHandleDeployApp_InvalidFuelFailsTheDeploy: an invalid fuel from the
// runtime must fail the deploy with a signed error payload, not crash the
// executor or be charged as a lower fee.
func TestHandleDeployApp_InvalidFuelFailsTheDeploy(t *testing.T) {
	for name, fuel := range invalidFuels {
		t.Run(name, func(t *testing.T) {
			runtime := &invalidFuelRuntime{MockRuntime: *NewMockRuntime(testLogger), override: "deploy", deployFuel: fuel}
			exec := newTestExecutor(t, runtime)
			req, wasmModule := newDeployRequest(t)

			var updatePayload *common.UpdatePayload
			var err error
			require.NotPanics(t, func() {
				updatePayload, _, err = exec.HandleDeployApp(context.Background(), req, nil, wasmModule)
			})
			require.NoError(t, err)
			require.NotNil(t, updatePayload)
			require.NotEqual(t, uint8(0), updatePayload.ErrorCode, "invalid fuel must fail the deploy")
			require.Equal(t, [32]byte{}, updatePayload.NewStateRoot)
		})
	}
}

// TestHandleProcessRequest_InvalidFuelFailsTheRequest covers the three places
// the request path adds guest fuel: the deposit, process_request and
// trusted_request. The request is otherwise valid, so the fuel is the only
// reason for it to fail.
func TestHandleProcessRequest_InvalidFuelFailsTheRequest(t *testing.T) {
	cases := []struct {
		name        string
		override    string
		requestType common.RequestType
		deposit     bool
	}{
		{name: "Deposit", override: "deposit", requestType: common.Process, deposit: true},
		{name: "Process", override: "process", requestType: common.Process},
		{name: "TrustProcess", override: "process", requestType: common.TrustProcess},
	}

	for _, tc := range cases {
		for fuelName, fuel := range invalidFuels {
			t.Run(tc.name+"/"+fuelName, func(t *testing.T) {
				runtime := &invalidFuelRuntime{
					MockRuntime: *NewMockRuntime(testLogger),
					override:    tc.override,
					depositFuel: fuel,
					processFuel: fuel,
				}
				exec := newTestExecutor(t, runtime)

				sender := ethCommon.HexToAddress("0x1111111111111111111111111111111111111111")
				userKey, err := crypto.GeneratePrivateKeyP521()
				require.NoError(t, err)
				appState := buildEncryptedAppState(t, exec, &sender, userKey.PublicKey())

				req := newProcessRequest()
				req.RequestType = tc.requestType
				req.Sender = sender
				if tc.requestType == common.TrustProcess {
					req.Payload = []byte("{}")
				} else {
					req.Payload = encryptPayload(t, userKey, exec.keySet.CommunicationKey.PublicKey(), []byte("{}"))
				}
				if tc.deposit {
					req.AssetAmount = common.ToBig(big.NewInt(1000))
				}

				var updatePayload *common.UpdatePayload
				require.NotPanics(t, func() {
					updatePayload, _, _, err = exec.HandleProcessRequest(context.Background(), req, appState, []byte("wasm"))
				})
				require.NoError(t, err)
				require.NotNil(t, updatePayload)
				require.NotEqual(t, uint8(0), updatePayload.ErrorCode, "invalid fuel must fail the request")
				require.Equal(t, updatePayload.PrevStateRoot, updatePayload.NewStateRoot, "a failed request must leave the state unchanged")
			})
		}
	}
}
