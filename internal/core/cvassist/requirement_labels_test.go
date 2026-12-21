package cvassist

import "testing"

func TestRequirementLabel(t *testing.T) {
	ev := Evidence{CV: map[string]string{"C1": "Built 3 n8n workflows for the marketing team."}}
	for _, c := range []struct {
		jd        string
		supported bool
	}{
		{"Required: Experience building n8n workflows for marketing.", true},
		{"Preferred: Experience with AWS.", false},
		{"Required: Experience with n8n and AWS.", false},
		{"Required: Experience with n8n and Figma.", false},
		{"Required: Experience with n8n and Marketo.", false},
		{"Bắt buộc: Kinh nghiệm với n8n.", true},
		{"Ưu tiên: Kinh nghiệm AWS.", false},
		{"Strong teamwork and communication", false},
		{"Required: Marketo and n8n", false},
		{"Required: Experience with Marketo and n8n", false},
	} {
		t.Run(c.jd, func(t *testing.T) {
			why := ungroundedRequirement(c.jd, []string{"C1"}, ev)
			if (why == "") != c.supported {
				t.Errorf("want supported=%t, got reason=%q", c.supported, why)
			}
		})
	}
}
