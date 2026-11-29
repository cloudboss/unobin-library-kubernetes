package v1

func daemonSetRequiredNodeTerm(s *DaemonSetSpec) *NodeTerm {
	selector := s.Template.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
	return &(*selector.NodeSelectorTerm)[0]
}

func daemonSetClaimSpec(s *DaemonSetSpec) *ClaimSpec {
	return &(*s.Template.Spec.Volume)[0].Ephemeral.VolumeClaimTemplate.Spec
}
