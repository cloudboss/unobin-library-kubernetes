package v1

func requiredNodeTerm(s *DeploymentSpec) *NodeTerm {
	selector := s.Template.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
	return &(*selector.NodeSelectorTerm)[0]
}

func claimSpec(s *DeploymentSpec) *ClaimSpec {
	return &(*s.Template.Spec.Volume)[0].Ephemeral.VolumeClaimTemplate.Spec
}
