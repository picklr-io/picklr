package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStopErr(t *testing.T) {
	stop, requestStop := context.WithCancel(context.Background())
	ctx, cancel := context.WithCancel(WithStop(context.Background(), stop))
	assert.NoError(t, stopErr(ctx))
	requestStop()
	assert.ErrorIs(t, stopErr(ctx), ErrInterrupted)
	cancel()
	assert.True(t, errors.Is(stopErr(ctx), context.Canceled), "ctx's own error first")
	assert.NoError(t, stopErr(context.Background()))
}
