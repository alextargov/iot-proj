package rule

import (
	"strconv"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/stretchr/testify/require"
)

func TestActionExecutionBudgetIncludesLongDelaysAndExternalWork(t *testing.T) {
	for _, tc := range []struct {
		name    string
		actions []model.RuleAction
		want    time.Duration
	}{
		{"empty", nil, actionSchedulingGrace},
		{"ten minute delay then command", []model.RuleAction{
			{Type: model.RuleActionDelay, DelaySeconds: 600},
			{Type: model.RuleActionDeviceOperation},
		}, actionSchedulingGrace + 10*time.Minute + actionWorkTimeout},
		{"cumulative delays and all external action kinds", []model.RuleAction{
			{Type: model.RuleActionDelay, DelaySeconds: 600},
			{Type: model.RuleActionNotification},
			{Type: model.RuleActionDelay, DelaySeconds: 1200},
			{Type: model.RuleActionDeviceOperation},
			{Type: model.RuleActionIntegration},
		}, actionSchedulingGrace + 30*time.Minute + 3*actionWorkTimeout},
		{"zero and negative delays are no-ops", []model.RuleAction{
			{Type: model.RuleActionDelay, DelaySeconds: 0},
			{Type: model.RuleActionDelay, DelaySeconds: -600},
			{Type: model.RuleActionNotification, DelaySeconds: 600},
		}, actionSchedulingGrace + actionWorkTimeout},
		{"maximum GraphQL delay remains valid", []model.RuleAction{
			{Type: model.RuleActionDelay, DelaySeconds: 2147483647},
			{Type: model.RuleActionDeviceOperation},
		}, actionSchedulingGrace + time.Duration(2147483647)*time.Second + actionWorkTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget, err := actionExecutionBudget(tc.actions)
			require.NoError(t, err)
			require.Equal(t, tc.want, budget)
		})
	}
}

func TestActionExecutionBudgetRejectsOverflowWithoutWrapping(t *testing.T) {
	// Individually valid GraphQL Int delays can overflow when accumulated.
	actions := make([]model.RuleAction, 5)
	for i := range actions {
		actions[i] = model.RuleAction{Type: model.RuleActionDelay, DelaySeconds: 2147483647}
	}
	budget, err := actionExecutionBudget(actions)
	require.ErrorContains(t, err, "maximum timer duration")
	require.Zero(t, budget)
	if strconv.IntSize == 64 {
		// A single oversized Go value must be checked before multiplication.
		budget, err = actionExecutionBudget([]model.RuleAction{{Type: model.RuleActionDelay, DelaySeconds: int(^uint(0) >> 1)}})
		require.Error(t, err)
		require.Zero(t, budget)
		// Check that external-work overhead also participates in overflow checks,
		// even when the configured delay alone still fits.
		seconds := int((maxActionDuration - actionSchedulingGrace) / time.Second)
		budget, err = actionExecutionBudget([]model.RuleAction{{Type: model.RuleActionDelay, DelaySeconds: seconds}})
		require.NoError(t, err)
		require.Positive(t, budget)
		budget, err = actionExecutionBudget([]model.RuleAction{
			{Type: model.RuleActionDelay, DelaySeconds: seconds},
			{Type: model.RuleActionIntegration},
		})
		require.Error(t, err)
		require.Zero(t, budget)
	}
}
