-- V5: Devices and the alerts queued for them (alerts module, WebSocket demo)

CREATE TABLE IF NOT EXISTS device (
    id VARCHAR(64) PRIMARY KEY,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL
);

-- An alert stays pending until its device acknowledges it. The identity id gives
-- the order alerts are sent in.
CREATE TABLE IF NOT EXISTS device_alert (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    device_id VARCHAR(64) NOT NULL REFERENCES device (id),
    title VARCHAR(100) NOT NULL,
    body VARCHAR(500) NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL,
    acknowledged_at TIMESTAMP WITH TIME ZONE
);

-- Every connected device polls its pending alerts, so the poll reads this index only.
CREATE INDEX IF NOT EXISTS idx_device_alert_pending
    ON device_alert (device_id, id)
    WHERE acknowledged_at IS NULL;

-- demo-script belongs to scripts/live-alerts-demo.sh, which acknowledges all its alerts.
INSERT INTO device (id, created_at) VALUES
    ('phone-1', CURRENT_TIMESTAMP),
    ('phone-2', CURRENT_TIMESTAMP),
    ('demo-script', CURRENT_TIMESTAMP)
ON CONFLICT (id) DO NOTHING;
