package blockchain

import (
	"context"
	"fmt"
	"math/big"
	"sync"
	"sync/atomic"
	"testing"

	ethCommon "github.com/ethereum/go-ethereum/common"
	"github.com/HorizenOfficial/vela/pkg/blockchain/contracts/processorendpoint"
	"github.com/HorizenOfficial/vela/pkg/common"
	"github.com/stretchr/testify/require"
)

// revertError is the error text BlockChainClient returns for a ProcessorEndpoint revert.
func revertError(revert any) string {
	return fmt.Sprintf("failed to submit transaction: contract revert: %T", revert)
}

func TestMockClient_SubmitDeployRequestWithTrigger(t *testing.T) {
	ctx := context.Background()
	trigger := ethCommon.HexToAddress("0x1111111111111111111111111111111111111111")

	t.Run("registers a contract trigger", func(t *testing.T) {
		c := NewMockClient()
		c.SetCode(trigger, []byte{0x60})

		appID, requestID, _, err := c.SubmitDeployRequestWithTrigger(ctx, 0, []byte("payload"), trigger, big.NewInt(100))
		require.NoError(t, err)
		require.Equal(t, trigger, c.GetTriggerContract(appID))

		pending, err := c.GetPendingRequests(ctx)
		require.NoError(t, err)
		require.Len(t, pending, 1)
		require.Equal(t, requestID, pending[0].RequestID)
		require.Equal(t, common.Deploy, pending[0].RequestType)
	})

	t.Run("zero address registers no trigger", func(t *testing.T) {
		c := NewMockClient()

		appID, _, _, err := c.SubmitDeployRequestWithTrigger(ctx, 0, []byte("payload"), ethCommon.Address{}, big.NewInt(100))
		require.NoError(t, err)
		require.Equal(t, ethCommon.Address{}, c.GetTriggerContract(appID))
	})

	t.Run("rejects a trigger with no code", func(t *testing.T) {
		c := NewMockClient()

		_, _, _, err := c.SubmitDeployRequestWithTrigger(ctx, 0, []byte("payload"), trigger, big.NewInt(100))
		require.EqualError(t, err, revertError(&processorendpoint.ProcessorEndpointTriggerCannotBeEOA{}))

		pending, err := c.GetPendingRequests(ctx)
		require.NoError(t, err)
		require.Empty(t, pending, "a rejected deploy must not be queued")
	})

	t.Run("rejects a trigger already registered", func(t *testing.T) {
		c := NewMockClient()
		c.SetCode(trigger, []byte{0x60})
		_, _, _, err := c.SubmitDeployRequestWithTrigger(ctx, 0, []byte("payload"), trigger, big.NewInt(100))
		require.NoError(t, err)

		_, _, _, err = c.SubmitDeployRequestWithTrigger(ctx, 0, []byte("payload"), trigger, big.NewInt(100))
		require.EqualError(t, err, revertError(&processorendpoint.ProcessorEndpointTriggerAlreadyRegistered{}))

		pending, err := c.GetPendingRequests(ctx)
		require.NoError(t, err)
		require.Len(t, pending, 1, "a rejected deploy must not be queued")
	})

	t.Run("concurrent calls register a trigger once", func(t *testing.T) {
		c := NewMockClient()
		c.SetCode(trigger, []byte{0x60})

		const callers = 20
		var succeeded atomic.Int32
		var wg sync.WaitGroup
		start := make(chan struct{})
		for range callers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if _, _, _, err := c.SubmitDeployRequestWithTrigger(ctx, 0, []byte("payload"), trigger, big.NewInt(100)); err == nil {
					succeeded.Add(1)
				}
			}()
		}
		close(start)
		wg.Wait()

		require.EqualValues(t, 1, succeeded.Load())
		pending, err := c.GetPendingRequests(ctx)
		require.NoError(t, err)
		require.Len(t, pending, 1)
	})
}
