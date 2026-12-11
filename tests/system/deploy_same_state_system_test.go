package system

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/HorizenOfficial/vela/pkg/common"
	commontestutil "github.com/HorizenOfficial/vela/pkg/common/testutil"
	"github.com/HorizenOfficial/vela/pkg/testutil"
	wasmtime "github.com/bytecodealliance/wasmtime-go/v50"
	"github.com/stretchr/testify/require"
)

// appIDIndependentDeployWat is a guest whose deploy ignores both the appId and the
// constructor params and always returns the same initial state. Two deploys of it
// therefore produce identical initial app data, unlike app/simple and app/trigger,
// which embed the appId in their state.
const appIDIndependentDeployWat = `(module
  (memory (export "memory") 1)

  ;; deploy result at offset 300: 4-byte LE length (25) + JSON
  (data (i32.const 300) "\19\00\00\00" "{\"state\":[],\"fuel\":\"0x1\"}")

  (func (export "deploy") (param i64 i32 i32) (result i32) i32.const 300)
  (func (export "allocate") (param i32) (result i32) i32.const 500)
  (func (export "deallocate") (param i32 i32))
)`

// TestDeploySameWasmAndParamsUnderTwoAppIDs deploys the same WASM with the same
// constructor params under two application IDs, one after the other. Both deploys
// must complete and each app must have its own state stored.
func TestDeploySameWasmAndParamsUnderTwoAppIDs(t *testing.T) {
	suite := testutil.NewSystemTestSuite(t, "wasm-runtime", consoleLogConfig(), consoleLogConfig())
	defer suite.Cleanup()

	wasmBytecode, err := wasmtime.Wat2Wasm(appIDIndependentDeployWat)
	require.NoError(t, err)

	require.NoError(t, suite.StartExecutor())
	require.NoError(t, suite.StartManager())

	timeout := 20 * time.Second
	params := json.RawMessage(`{"init":1}`)

	app1 := common.NewApplicationId(1)
	req1 := commontestutil.GenerateRandomRequestID()
	submitDeploy(t, suite, app1, req1, uploadArtifactAndBuildDescriptorPayloadWithParams(t, suite, wasmBytecode, params))
	require.NoError(t, suite.AssertRequestCompleted(req1, timeout), "first deploy must complete")
	app1State, err := suite.WaitForAppStateInDB(app1, timeout)
	require.NoError(t, err)

	app2 := common.NewApplicationId(2)
	req2 := commontestutil.GenerateRandomRequestID()
	submitDeploy(t, suite, app2, req2, uploadArtifactAndBuildDescriptorPayloadWithParams(t, suite, wasmBytecode, params))
	require.NoError(t, suite.AssertRequestCompleted(req2, timeout), "second deploy, same wasm and params under a new app ID, must complete")

	app2State, err := suite.WaitForAppStateInDB(app2, timeout)
	require.NoError(t, err, "second app's state must be stored")
	require.Equal(t, app2, app2State.ApplicationID)

	app1StateAfter, err := suite.WaitForAppStateInDB(app1, timeout)
	require.NoError(t, err)
	require.Equal(t, app1State, app1StateAfter, "deploying the second app must not alter the first app's state")
}
