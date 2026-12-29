-- V6: A device for scripts/live-alerts-demo.sh alone: the script acknowledges all its alerts

INSERT INTO device (id, created_at) VALUES
    ('demo-script', CURRENT_TIMESTAMP)
ON CONFLICT (id) DO NOTHING;
