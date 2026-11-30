// The config of an EKS cluster, as provider aws accepts it. A chart copies
// this file into the template.cue key of the provider registration. The
// provider checks the same rules in Go (pkg/provider/config.go); a unit test
// fails when the two name different fields.
#ProviderConfig: {
	// The name of the EKS cluster.
	clusterName: !="" & =~"^[0-9A-Za-z][0-9A-Za-z_-]{0,99}$"
	// The AWS region of the cluster.
	region: !="" & =~"^[a-z]{2}(-[a-z]+)+-[0-9]+$"
	// The spoke role to assume. It must be on the provider's allowlist.
	roleArn: !="" & =~"^arn:aws[a-z-]*:iam::[0-9]{12}:role/[A-Za-z0-9_+=,.@/-]+$"
	// The external ID the spoke role's trust policy requires.
	externalId: string & !=""
}
