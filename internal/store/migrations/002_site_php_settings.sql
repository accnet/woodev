-- Add per-site PHP-FPM pool settings JSON column (RT-12 / RT-14)
ALTER TABLE sites ADD COLUMN php_settings_json TEXT NOT NULL DEFAULT '{}';
