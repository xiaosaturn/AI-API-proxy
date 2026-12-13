ALTER TABLE referral_settings ADD COLUMN registration_bonus_microusd bigint NOT NULL DEFAULT 10000000 CHECK (registration_bonus_microusd BETWEEN 0 AND 1000000000);
