ALTER TABLE business_profiles
  ADD COLUMN IF NOT EXISTS budget_range TEXT
    CHECK (budget_range IN (
      'under_500k',
      '500k_1m',
      '1m_5m',
      '5m_plus',
      'not_sure'
    ));
