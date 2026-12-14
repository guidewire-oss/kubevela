// The facts of the cluster vela-core runs on. One Config made from this template,
// vela-system/cluster-info, is read as context.clusterInfo by crate and addon
// conditions, definition templates and DefKit placement. A ConfigTemplate in
// vela-system labelled config.oam.dev/extends=cluster-info adds fields to it; it
// may not redeclare these.
metadata: {
	name:        "cluster-info"
	alias:       "Cluster Info"
	description: "Facts about the hub cluster, read as context.clusterInfo."
	scope:       "system"
	sensitive:   false
}

template: {
	parameter: {
		// +usage=Name of the cluster
		clusterName: string & !=""
		// +usage=Cloud or platform provider, e.g. aws, gcp, azure
		provider: string & !=""
		// +usage=Region the cluster runs in
		region: string & !=""
		// +usage=Cloud account or project the cluster belongs to
		accountId?: string & !=""
	}
}
