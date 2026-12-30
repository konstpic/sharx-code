-- Delivery claims are independent of settings, including settings resets and restores.
CREATE TABLE IF NOT EXISTS panel_notification_receipts (
    event TEXT NOT NULL,
    recipient BIGINT NOT NULL,
    PRIMARY KEY (event, recipient)
);
