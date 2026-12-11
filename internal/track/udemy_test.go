package track

import (
	"testing"

	"github.com/google/uuid"
)

func TestNormalizeLecture(t *testing.T) {
	cases := map[string]string{
		"Lab Solution - Pods (optional)":                  "solution pods",
		"Solution - Application Failure : (Optional)":     "solution application failure",
		"Practice Test - Application Failure":             "lab application failure",
		"Lab - Application Failure":                       "lab application failure",
		"(2025 Updates)Lab – Admission Controllers":       "lab admission controllers",
		"(2025 Updates) Horizontal Pod Autoscaler (HPA)?": "horizontal pod autoscaler hpa",
		"Docker-vs-ContainerD":                            "docker vs containerd",
		"Configuração de Rede":                            "configuracao de rede",
	}
	for in, want := range cases {
		if got := normalizeLecture(in); got != want {
			t.Errorf("normalizeLecture(%q) = %q, want %q", in, got, want)
		}
	}
	if normalizeSection("3. Scheduling") != normalizeSection("Scheduling") {
		t.Error("section numbering should be ignored")
	}
	if normalizeSection("Helm Basics (2025 Updates)") != "helm basics" {
		t.Errorf("got %q", normalizeSection("Helm Basics (2025 Updates)"))
	}
}

func TestIsOptionalLecture(t *testing.T) {
	if !isOptionalLecture("Lab Solution - Pods (optional)") || !isOptionalLecture("Solution : ( Optional )") {
		t.Error("optional lectures not detected")
	}
	if isOptionalLecture("Lab - Pods") {
		t.Error("lab is not optional")
	}
}

func TestLectureList(t *testing.T) {
	desc := "Estude os componentes.\n\n**Aulas na Udemy**\n\n- Cluster Architecture\n- `Kube-API Server`\n* Kubelet\n1. Kube Proxy\n\nDepois faça o lab.\n- not part of the list"
	got := lectureList(desc)
	want := []string{"Cluster Architecture", "Kube-API Server", "Kubelet", "Kube Proxy"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for k := range want {
		if got[k] != want[k] {
			t.Errorf("item %d = %q, want %q", k, got[k], want[k])
		}
	}
	if lectureList("sem lista aqui\n- Pods") != nil {
		t.Error("a list without the header is not a lecture list")
	}
}

func TestPickCandidate(t *testing.T) {
	modA, modB := uuid.New(), uuid.New()
	mk := func(mod uuid.UUID, title string) *udemyCandidate {
		n := normalizeLecture(title)
		return &udemyCandidate{stepID: uuid.New(), moduleID: mod, norm: n, words: wordSet(n)}
	}
	introB := mk(modB, "Section Introduction")
	introA := mk(modA, "Section Introduction")
	fuzzy := mk(modA, "Deploy with Kubeadm - Provision VMs with Vagrant")
	cands := []*udemyCandidate{introB, introA, fuzzy}

	if got := pickCandidate(cands, normalizeLecture("Section Introduction"), &modA); got != introA {
		t.Error("exact title in the section's module should win")
	}
	if got := pickCandidate(cands, normalizeLecture("Section Introduction"), nil); got != introB {
		t.Error("without a module the first exact title should win")
	}
	if got := pickCandidate(cands, normalizeLecture("Deploy with Kubeadm: Provision the VMs with Vagrant"), &modA); got != fuzzy {
		t.Error("a close title in the module should match")
	}
	if got := pickCandidate(cands, normalizeLecture("Deploy with Kubeadm: Provision the VMs with Vagrant"), &modB); got != nil {
		t.Error("close titles match only inside the section's module")
	}
	fuzzy.claimed = true
	if got := pickCandidate(cands, normalizeLecture("Deploy with Kubeadm - Provision VMs with Vagrant"), &modA); got != nil {
		t.Error("a claimed title cannot match twice")
	}
}
