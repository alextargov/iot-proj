package devicetools

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestGraphQLContractAndWriteAuthorization(t *testing.T) {
	data, err := os.ReadFile("../../pkg/graphql/device_tools.graphql")
	require.NoError(t, err)
	schema, err := gqlparser.LoadSchema(
		&ast.Source{Name: "base", Input: `scalar Timestamp
enum Role { ADMIN OPERATOR VIEWER }
directive @hasRole(minimum: Role!) on FIELD_DEFINITION
type Query { placeholder: Boolean }
type Mutation { placeholder: Boolean }`},
		&ast.Source{Name: "device_tools.graphql", Input: string(data)},
	)
	require.NoError(t, err)
	for _, name := range []string{"deviceSimulators", "discoveredDevices"} {
		field := schema.Query.Fields.ForName(name)
		require.NotNil(t, field)
		require.True(t, field.Type.NonNull)
		require.True(t, field.Type.Elem.NonNull)
	}
	for _, name := range []string{"createDeviceSimulator", "updateDeviceSimulator", "deleteDeviceSimulator", "setDeviceSimulatorState", "reportDiscoveredDevices", "removeDiscoveredDevice"} {
		field := schema.Mutation.Fields.ForName(name)
		require.NotNil(t, field)
		directive := field.Directives.ForName("hasRole")
		require.NotNil(t, directive)
		require.Equal(t, "OPERATOR", directive.Arguments.ForName("minimum").Value.Raw)
	}
	require.Nil(t, schema.Mutation.Fields.ForName("discoverDevices"), "network scans must not be exposed by default")
	input := schema.Types["DeviceSimulatorInput"]
	require.Equal(t, "60", input.Fields.ForName("periodSeconds").DefaultValue.Raw)
	require.Equal(t, "true", input.Fields.ForName("simulateOperations").DefaultValue.Raw)
}
