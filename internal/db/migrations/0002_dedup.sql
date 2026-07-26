ALTER TABLE receipts ADD COLUMN IF NOT EXISTS receipt_no   TEXT NOT NULL DEFAULT '';
ALTER TABLE receipts ADD COLUMN IF NOT EXISTS trace_no     TEXT NOT NULL DEFAULT '';
ALTER TABLE receipts ADD COLUMN IF NOT EXISTS image_sha256 TEXT NOT NULL DEFAULT '';
ALTER TABLE receipts ADD COLUMN IF NOT EXISTS dedup_key    TEXT NOT NULL DEFAULT '';

-- A receipt's dedup_key is a stable fingerprint (printed receipt-no when available,
-- else an image content hash). Unique per non-empty key so re-ingesting is rejected.
CREATE UNIQUE INDEX IF NOT EXISTS idx_receipts_dedup_key
    ON receipts (dedup_key) WHERE dedup_key <> '';
CREATE INDEX IF NOT EXISTS idx_receipts_image_sha256
    ON receipts (image_sha256) WHERE image_sha256 <> '';
