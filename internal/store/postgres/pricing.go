package postgres

import (
	"context"

	"relay/internal/domain"
)

// EffectivePriceMultipliers returns the active multiplier visible to a user.
// Personal users receive their matching override when present. Organization
// members always receive the organization multiplier, or the platform value
// when the organization has not configured one.
func (s *Store) EffectivePriceMultipliers(ctx context.Context, userID string) ([]domain.EffectivePriceMultiplier, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.model,p.price_type,p.image_size,p.image_quality,
			CASE
				WHEN u.organization_id IS NOT NULL THEN COALESCE(org.multiplier_ppm,p.multiplier_ppm)
				ELSE COALESCE(o.multiplier_ppm,p.multiplier_ppm)
			END AS effective_multiplier_ppm,
			CASE
				WHEN u.organization_id IS NOT NULL AND org.multiplier_ppm IS NOT NULL THEN 'organization'
				WHEN u.organization_id IS NULL AND o.id IS NOT NULL THEN 'user'
				ELSE 'platform'
			END AS multiplier_source
		FROM users u
		CROSS JOIN model_prices p
		LEFT JOIN organizations org ON org.id=u.organization_id
		LEFT JOIN user_price_overrides o
		  ON o.user_id=u.id AND o.model=p.model AND o.price_type=p.price_type
		 AND o.image_size=p.image_size AND o.image_quality=p.image_quality AND o.active=true
		WHERE u.id=$1 AND p.active=true
		ORDER BY p.model,p.price_type,p.image_size,p.image_quality`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]domain.EffectivePriceMultiplier, 0)
	for rows.Next() {
		var item domain.EffectivePriceMultiplier
		if err := rows.Scan(&item.Model, &item.PriceType, &item.ImageSize, &item.ImageQuality, &item.MultiplierPPM, &item.Source); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
