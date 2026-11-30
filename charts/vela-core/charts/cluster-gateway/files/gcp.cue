// The config of a GKE cluster, as provider gcp accepts it. A chart copies
// this file into the template.cue key of the provider registration. The
// provider checks the same rules in Go (pkg/provider/config.go); a unit test
// fails when the two name different fields.
#ProviderConfig: {
	// The project of the cluster.
	projectId: !="" & =~"^[a-z][a-z0-9-]{4,28}[a-z0-9]$"
	// The region or the zone of the cluster.
	location: !="" & =~"^[a-z]+-[a-z]+[0-9]+(-[a-z])?$"
	// The name of the GKE cluster.
	clusterName: !="" & =~"^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$"
	// The Google service account to impersonate. It must be on the
	// provider's allowlist. Default: the provider's own identity.
	serviceAccountEmail?: =~"^[a-z0-9-]+@[a-z0-9.-]+\\.gserviceaccount\\.com$"
}
