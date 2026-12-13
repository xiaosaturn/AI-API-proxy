package domain

import "time"

type Organization struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Contact         string    `json:"contact"`
	Status          string    `json:"status"`
	BalanceMicrousd int64     `json:"balance_microusd"`
	MultiplierPPM   *int64    `json:"multiplier_ppm"`
	ModelAllowlist  []string  `json:"model_allowlist"`
	CreatedAt       time.Time `json:"created_at"`
}
type OrganizationMember struct {
	OrganizationID        string   `json:"organization_id"`
	OrganizationName      string   `json:"organization_name"`
	OrganizationStatus    string   `json:"organization_status"`
	UserID                string   `json:"user_id"`
	Name                  string   `json:"name"`
	Email                 string   `json:"email"`
	Role                  string   `json:"role"`
	Status                string   `json:"status"`
	SpendingLimitMicrousd int64    `json:"spending_limit_microusd"`
	SpentMicrousd         int64    `json:"spent_microusd"`
	ReservedMicrousd      int64    `json:"reserved_microusd"`
	AvailableMicrousd     int64    `json:"available_microusd"`
	ModelAllowlist        []string `json:"model_allowlist"`
	OrganizationModels    []string `json:"organization_models"`
	Note                  string   `json:"note"`
	MustChangePassword    bool     `json:"must_change_password"`
}
