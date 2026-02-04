package database

const schemaSQL = `
-- Files table: cache probe results & processing state
CREATE TABLE IF NOT EXISTS files (
    path TEXT PRIMARY KEY,
    size_bytes INTEGER NOT NULL,
    duration_sec REAL,
    width INTEGER,
    height INTEGER,
    codec TEXT,
    pix_fmt TEXT,
    bitrate_mbps REAL,
    is_hdr BOOLEAN DEFAULT 0,
    last_probed_at TIMESTAMP,
    file_modified_at TIMESTAMP,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

-- Processing history
CREATE TABLE IF NOT EXISTS processing_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    path TEXT NOT NULL,
    action TEXT NOT NULL,  -- CANDIDATE, ENCODED, REPLACED, SKIPPED, FAILED, PROBED
    timestamp TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    old_size_bytes INTEGER,
    new_size_bytes INTEGER,
    savings_bytes INTEGER,
    savings_pct REAL,
    gpu_decode_used BOOLEAN,
    reason TEXT,
    error TEXT
);

-- Configuration snapshots for runs
CREATE TABLE IF NOT EXISTS runs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    started_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    completed_at TIMESTAMP,
    root_path TEXT,
    workers INTEGER,
    config_json TEXT
);

-- Statistics aggregates
CREATE TABLE IF NOT EXISTS stats (
    run_id INTEGER PRIMARY KEY,
    files_replaced INTEGER DEFAULT 0,
    files_skipped INTEGER DEFAULT 0,
    files_failed INTEGER DEFAULT 0,
    files_probed INTEGER DEFAULT 0,
    total_savings_bytes INTEGER DEFAULT 0,
    FOREIGN KEY (run_id) REFERENCES runs(id)
);

-- Indexes for common queries
CREATE INDEX IF NOT EXISTS idx_files_bitrate ON files(bitrate_mbps);
CREATE INDEX IF NOT EXISTS idx_files_height ON files(height);
CREATE INDEX IF NOT EXISTS idx_files_is_hdr ON files(is_hdr);
CREATE INDEX IF NOT EXISTS idx_processing_log_path ON processing_log(path);
CREATE INDEX IF NOT EXISTS idx_processing_log_action ON processing_log(action);
CREATE INDEX IF NOT EXISTS idx_processing_log_timestamp ON processing_log(timestamp);
`
