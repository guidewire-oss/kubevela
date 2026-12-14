crate:   "cloud-storage"
version: "1.0.0"

// The install fails, naming them, when the cluster does not set these facts.
context: required: ["provider", "region"]
