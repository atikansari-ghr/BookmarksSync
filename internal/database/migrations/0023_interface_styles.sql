-- Interface styles (spec section 4).
--
-- The older combined themes become a style plus an accent palette, so nobody's
-- saved choice is discarded: Classic becomes the solid Clean style with the slate
-- palette, and each Glass theme becomes the Glass style with its own palette. The
-- original ui.theme rows stay in place. Accounts that never chose a theme get no
-- rows and open in the Hybrid default.

INSERT OR IGNORE INTO user_settings (user_id, key, value, updated_at)
SELECT user_id, 'ui.style', CASE value WHEN 'classic' THEN 'clean' ELSE 'glass' END, updated_at
FROM user_settings
WHERE key = 'ui.theme' AND value IN ('classic', 'ocean-glass', 'midnight-glass', 'warm-glass');

INSERT OR IGNORE INTO user_settings (user_id, key, value, updated_at)
SELECT user_id, 'ui.accent',
       CASE value WHEN 'classic' THEN 'slate' WHEN 'midnight-glass' THEN 'midnight' WHEN 'warm-glass' THEN 'warm' ELSE 'ocean' END,
       updated_at
FROM user_settings
WHERE key = 'ui.theme' AND value IN ('classic', 'ocean-glass', 'midnight-glass', 'warm-glass');

INSERT OR IGNORE INTO user_setting_defaults (user_id, key, value, updated_at)
SELECT user_id, 'ui.style', CASE value WHEN 'classic' THEN 'clean' ELSE 'glass' END, updated_at
FROM user_setting_defaults
WHERE key = 'ui.theme' AND value IN ('classic', 'ocean-glass', 'midnight-glass', 'warm-glass');

INSERT OR IGNORE INTO user_setting_defaults (user_id, key, value, updated_at)
SELECT user_id, 'ui.accent',
       CASE value WHEN 'classic' THEN 'slate' WHEN 'midnight-glass' THEN 'midnight' WHEN 'warm-glass' THEN 'warm' ELSE 'ocean' END,
       updated_at
FROM user_setting_defaults
WHERE key = 'ui.theme' AND value IN ('classic', 'ocean-glass', 'midnight-glass', 'warm-glass');
