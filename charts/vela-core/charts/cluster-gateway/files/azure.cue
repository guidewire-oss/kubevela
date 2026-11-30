// The config of an AKS cluster, as provider azure accepts it. A chart copies
// this file into the template.cue key of the provider registration. The
// provider checks the same rules in Go (pkg/provider/config.go); a unit test
// fails when the two name different fields.
#GUID: =~"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$"

#ProviderConfig: {
	// The subscription of the cluster.
	subscriptionId: !="" & #GUID
	// The resource group of the cluster.
	resourceGroup: !="" & =~"^[A-Za-z0-9_().-]{0,89}[A-Za-z0-9_()-]$"
	// The name of the AKS cluster.
	clusterName: !="" & =~"^[A-Za-z0-9]([A-Za-z0-9_-]{0,61}[A-Za-z0-9])?$"
	// The Entra ID tenant. Default: the tenant of the provider's identity.
	tenantId?: #GUID
	// The client ID of the managed identity to act as. Default: the
	// provider's own identity.
	clientId?: #GUID
}
