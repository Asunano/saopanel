package agentcore

import "net/http"

// requireDestructiveConfirm extends the §4.7 confirm dispatch to the Docker
// targets whose id travels in the path and repeats in the query. Compose down is
// the one target whose confirm travels in the body (api_docker_compose.go).
// Every earlier destructive tool keeps its own rule through requireApprovalConfirm.
func requireDestructiveConfirm(w http.ResponseWriter, r *http.Request, tool string,
	body []byte, rid string) bool {
	switch tool {
	case apiToolDockerContainerRemove, apiToolDockerImageRemove, apiToolDockerImagePrune,
		apiToolDockerContainerPrune, apiToolDockerVolumePrune,
		apiToolDockerNetworkPrune, apiToolDockerBuildPrune:
		return requireDockerConfirm(w, r, tool, rid)
	case apiToolDockerComposeDown:
		return requireComposeDownConfirm(w, r, body, rid)
	}
	return requireApprovalConfirm(w, r, tool, body, rid)
}
