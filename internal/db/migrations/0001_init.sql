CREATE TABLE IF NOT EXISTS receipts (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    store        TEXT        NOT NULL DEFAULT '',
    purchased_at DATE,
    total_cents  BIGINT      NOT NULL DEFAULT 0,
    submitted_by TEXT        NOT NULL DEFAULT 'Dennis',
    image_path   TEXT        NOT NULL DEFAULT '',
    status       TEXT        NOT NULL DEFAULT 'extracted',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS receipt_items (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    receipt_id       BIGINT  NOT NULL REFERENCES receipts(id) ON DELETE CASCADE,
    name             TEXT    NOT NULL DEFAULT '',
    quantity         NUMERIC NOT NULL DEFAULT 1,
    unit_price_cents BIGINT  NOT NULL DEFAULT 0,
    line_total_cents BIGINT  NOT NULL DEFAULT 0,
    tax_class        TEXT    NOT NULL DEFAULT '',
    position         INT     NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_receipt_items_receipt ON receipt_items(receipt_id);
CREATE INDEX IF NOT EXISTS idx_receipt_items_name_lower ON receipt_items(lower(name));

CREATE TABLE IF NOT EXISTS tags (
    id   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name TEXT NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS item_tags (
    item_id BIGINT NOT NULL REFERENCES receipt_items(id) ON DELETE CASCADE,
    tag_id  BIGINT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY (item_id, tag_id)
);

CREATE TABLE IF NOT EXISTS extractions (
    id                BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    receipt_id        BIGINT  NOT NULL REFERENCES receipts(id) ON DELETE CASCADE,
    model             TEXT    NOT NULL DEFAULT '',
    raw_response      JSONB,
    prompt_tokens     INT     NOT NULL DEFAULT 0,
    completion_tokens INT     NOT NULL DEFAULT 0,
    cost_usd          DOUBLE PRECISION NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_extractions_receipt ON extractions(receipt_id);
