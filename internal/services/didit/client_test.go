package didit

import (
	"encoding/json"
	"testing"
)

func TestDecisionResponseChecksFromWebhookEnvelope(t *testing.T) {
	raw := []byte(`{
		"session_id": "s1",
		"status": "Approved",
		"decision": {
			"id_verifications": [{"first_name": "Ada", "last_name": "Lovelace"}],
			"liveness_checks": [{"status": "Approved", "score": 0.98}],
			"face_matches": [{"status": "Approved", "score": 0.97}]
		}
	}`)

	var response DecisionResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatalf("decode: %v", err)
	}

	checks := response.Checks()
	if checks == nil {
		t.Fatal("expected checks from the nested webhook envelope")
	}
	if len(checks.IDVerifications) != 1 || checks.IDVerifications[0].FirstName != "Ada" {
		t.Fatalf("unexpected id verifications: %#v", checks.IDVerifications)
	}
	if len(checks.LivenessChecks) != 1 || checks.LivenessChecks[0].Score == nil {
		t.Fatalf("unexpected liveness checks: %#v", checks.LivenessChecks)
	}
}

func TestDecisionResponseChecksFromDecisionEndpoint(t *testing.T) {
	// GET /v3/session/{id}/decision/ puts the plural arrays at the top level.
	raw := []byte(`{
		"session_id": "s1",
		"status": "Approved",
		"id_verifications": [{"document_number": "A123456789", "expiration_date": "2031-05-04"}],
		"liveness_checks": [{"status": "Approved", "score": 0.99}],
		"face_matches": [{"status": "Approved", "score": 0.96}],
		"reviews": [{"comment": "manual check"}]
	}`)

	var response DecisionResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatalf("decode: %v", err)
	}

	checks := response.Checks()
	if checks == nil {
		t.Fatal("expected checks from the top-level decision response")
	}
	if len(checks.IDVerifications) != 1 ||
		checks.IDVerifications[0].DocumentNumber != "A123456789" {
		t.Fatalf("unexpected id verifications: %#v", checks.IDVerifications)
	}
	if len(checks.Reviews) != 1 || checks.Reviews[0].Comment != "manual check" {
		t.Fatalf("unexpected reviews: %#v", checks.Reviews)
	}
}

func TestDecisionResponseChecksAbsent(t *testing.T) {
	var response DecisionResponse
	if err := json.Unmarshal([]byte(`{"session_id":"s1","status":"Not Started"}`), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if checks := response.Checks(); checks != nil {
		t.Fatalf("expected nil checks, got %#v", checks)
	}
}

func TestDecisionResponseChecksKYBFromDecisionEndpoint(t *testing.T) {
	raw := []byte(`{
		"session_id": "bs1",
		"session_kind": "business",
		"status": "Approved",
		"registry_checks": [{
			"status": "Approved",
			"node_id": "feature_kyb_registry",
			"data_resolved": true,
			"company": {
				"company_name": "Ada Kitchen Ltd",
				"registration_number": "RC-1234567",
				"country_code": "NGA",
				"registry_status": "active",
				"is_from_registry": true,
				"verification_status": "verified"
			},
			"warnings": []
		}]
	}`)

	var response DecisionResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatalf("decode: %v", err)
	}

	checks := response.Checks()
	if checks == nil || len(checks.RegistryChecks) != 1 {
		t.Fatalf("expected one registry check, got %#v", checks)
	}
	company := checks.RegistryChecks[0].Company
	if company == nil || company.CompanyName != "Ada Kitchen Ltd" ||
		company.RegistrationNumber != "RC-1234567" || company.CountryCode != "NGA" {
		t.Fatalf("unexpected company: %#v", company)
	}
}

func TestDecisionResponseChecksKYBFromWebhookEnvelope(t *testing.T) {
	raw := []byte(`{
		"session_id": "bs1",
		"status": "Approved",
		"decision": {
			"registry_checks": [{
				"company": {"company_name": "Ada Kitchen Ltd", "country_code": "NGA"}
			}]
		}
	}`)

	var response DecisionResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatalf("decode: %v", err)
	}

	checks := response.Checks()
	if checks == nil || len(checks.RegistryChecks) != 1 ||
		checks.RegistryChecks[0].Company == nil {
		t.Fatalf("expected registry checks from nested envelope, got %#v", checks)
	}
}
