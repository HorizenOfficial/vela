package wasm

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/big"
	"strings"
	"testing"

	"github.com/HorizenOfficial/vela/pkg/common"
	"github.com/HorizenOfficial/vela/pkg/common/apperrors"
	wasmtime "github.com/bytecodealliance/wasmtime-go/v50"
	ethCommon "github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
)

// fixedResultWat builds a module whose deploy, deposit, process_request and
// trusted_request exports all return the same result: a 4-byte LE length prefix
// followed by body, stored at offset 100.
func fixedResultWat(body string) string {
	var length [4]byte
	binary.LittleEndian.PutUint32(length[:], uint32(len(body)))
	var lengthEsc strings.Builder
	for _, b := range length {
		fmt.Fprintf(&lengthEsc, `\%02x`, b)
	}
	bodyEsc := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(body)

	return fmt.Sprintf(`(module
  (memory (export "memory") 1)

  (data (i32.const 100) "%s" "%s")

  (func (export "allocate") (param i32) (result i32) i32.const 500)
  (func (export "deallocate") (param i32 i32))

  (func (export "deploy") (param i64 i32 i32) (result i32) i32.const 100)
  (func (export "deposit") (param i64 i32 i32 i32 i32 i32 i32 i32 i32) (result i32) i32.const 100)
  (func (export "process_request") (param i64 i32 i32 i32 i32 i32 i32 i32) (result i32) i32.const 100)
  (func (export "trusted_request") (param i64 i32 i32 i32 i32) (result i32) i32.const 100)
)`, lengthEsc.String(), bodyEsc)
}

// guestFuelOp drives one runtime entry point against a fresh runtime and reports
// the fuel and the failure (nil on success).
type guestFuelOp struct {
	name string
	run  func(t *testing.T, r *WasmtimeRuntime, appId common.ApplicationIdType, wasm []byte) (*big.Int, *apperrors.RequestFailure, error)
}

var guestFuelOps = []guestFuelOp{
	{
		name: "Deploy",
		run: func(t *testing.T, r *WasmtimeRuntime, appId common.ApplicationIdType, wasm []byte) (*big.Int, *apperrors.RequestFailure, error) {
			_, fuel, err := r.Deploy(context.Background(), appId, nil, wasm)
			return fuel, nil, err
		},
	},
	{
		name: "Deposit",
		run: func(t *testing.T, r *WasmtimeRuntime, appId common.ApplicationIdType, wasm []byte) (*big.Int, *apperrors.RequestFailure, error) {
			_, _, _, fuel, failure := r.Deposit(context.Background(), appId, ethCommon.Address{}, ethCommon.Address{}, big.NewInt(1), []byte("{}"), wasm)
			return fuel, failure, nil
		},
	},
	{
		name: "Process",
		run: func(t *testing.T, r *WasmtimeRuntime, appId common.ApplicationIdType, wasm []byte) (*big.Int, *apperrors.RequestFailure, error) {
			_, _, _, _, _, fuel, failure := r.ProcessRequest(context.Background(), appId, ethCommon.Address{}, common.Process, []byte("{}"), []byte("{}"), wasm)
			return fuel, failure, nil
		},
	},
	{
		name: "TrustProcess",
		run: func(t *testing.T, r *WasmtimeRuntime, appId common.ApplicationIdType, wasm []byte) (*big.Int, *apperrors.RequestFailure, error) {
			_, _, _, _, _, fuel, failure := r.ProcessRequest(context.Background(), appId, ethCommon.Address{}, common.TrustProcess, []byte("{}"), []byte("{}"), wasm)
			return fuel, failure, nil
		},
	},
}

// TestGuestFuelFixtureIsValid is the control for TestInvalidGuestFuelIsGuestFault:
// the same module with a well-formed fuel succeeds on every entry point, so a
// failure there comes from the fuel value and not from the fixture.
func TestGuestFuelFixtureIsValid(t *testing.T) {
	wasmBytes, err := wasmtime.Wat2Wasm(fixedResultWat(`{"state":[],"fuel":"0x1"}`))
	require.NoError(t, err)

	for _, op := range guestFuelOps {
		t.Run(op.name, func(t *testing.T) {
			runtime := NewWasmtimeRuntime(testLogger, 0)
			defer runtime.Close()

			fuel, failure, err := op.run(t, runtime, common.NewApplicationId(1), wasmBytes)
			require.NoError(t, err)
			require.Nil(t, failure)
			require.Equal(t, int64(1), fuel.Int64())
		})
	}
}

// TestInvalidGuestFuelIsGuestFault: a result whose fuel is null, missing or
// negative is a malformed result, handled like one the host cannot parse — the
// call fails and the module is evicted. Before, null and missing fuel came back
// as a nil *big.Int and crashed the executor in the fee computation, and negative
// fuel lowered the fee.
func TestInvalidGuestFuelIsGuestFault(t *testing.T) {
	bodies := map[string]string{
		"null":     `{"state":[],"fuel":null}`,
		"missing":  `{"state":[]}`,
		"negative": `{"state":[],"fuel":"0x-64"}`,
	}

	for variant, body := range bodies {
		wasmBytes, err := wasmtime.Wat2Wasm(fixedResultWat(body))
		require.NoError(t, err)

		for _, op := range guestFuelOps {
			t.Run(variant+"/"+op.name, func(t *testing.T) {
				runtime := NewWasmtimeRuntime(testLogger, 0)
				defer runtime.Close()

				appId := common.NewApplicationId(1)
				_, failure, err := op.run(t, runtime, appId, wasmBytes)
				if op.name == "Deploy" {
					require.Error(t, err)
				} else {
					require.NotNil(t, failure)
					require.Equal(t, apperrors.CodeJsonUnmarshalError, failure.RequestError)
				}
				require.False(t, isCached(runtime, appId), "a guest that returned invalid fuel must be evicted")
			})
		}
	}
}
