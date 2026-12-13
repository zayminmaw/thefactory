-- CreateCard used to drop allow_protected and risk_reasons_json, so the
-- initializer and setup cards lost their permission to edit .factory/.
-- Restore it on cards that are still open.
UPDATE cards SET allow_protected = 1 WHERE kind IN ('initializer', 'setup') AND column_name != 'done';
UPDATE cards SET risk_reasons_json = '["high: initializer card"]' WHERE kind = 'initializer' AND risk_reasons_json = '[]';
UPDATE cards SET risk_reasons_json = '["high: setup card (writes .factory/)"]' WHERE kind = 'setup' AND risk_reasons_json = '[]';
