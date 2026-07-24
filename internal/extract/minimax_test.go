package extract

import "testing"

func TestNormalizeKey(t *testing.T) {
	cases := map[string]string{
		"Referred By":    "referred_by",
		"University":     "university",
		"  Course-Name ": "course_name",
		"GPA/Score":      "gpa_score",
		"ad_set":         "ad_set",
		"":               "",
	}
	for in, want := range cases {
		if got := NormalizeKey(in); got != want {
			t.Errorf("NormalizeKey(%q)=%q want %q", in, got, want)
		}
	}
}

func TestFieldsFlatten(t *testing.T) {
	f := Fields{
		Name:            "Ada",
		University:      "MIT",
		ReferredBy:      "Bob",
		Notes:           "interested",
		SourceType:      "instagram_post",
		AdSet:           "NeatCV Malayalam CV ₹199",
		InstagramPostID: "DbGxk9mMlmh",
		InstagramURL:    "https://www.instagram.com/p/DbGxk9mMlmh/",
		Country:         "India",
		Language:        "malayalam",
		WhatsAppName:    "Ada",
		Extra: map[string]string{
			"Program": "CS",
		},
	}
	m := f.Flatten()
	if m["name"] != "Ada" || m["university"] != "MIT" || m["referred_by"] != "Bob" {
		t.Fatalf("unexpected flatten core: %#v", m)
	}
	if m["ad_set"] != "NeatCV Malayalam CV ₹199" {
		t.Fatalf("ad_set missing: %#v", m)
	}
	if m["instagram_post_id"] != "DbGxk9mMlmh" {
		t.Fatalf("instagram_post_id missing: %#v", m)
	}
	if m["program"] != "CS" {
		t.Fatalf("extra not flattened: %#v", m)
	}
}
