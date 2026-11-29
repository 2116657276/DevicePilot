-- name: GetUserByEmail :one
SELECT id, email, password_hash, display_name, role, created_at
FROM users
WHERE email = $1;

-- name: GetUserByID :one
SELECT id, email, display_name, role, created_at
FROM users
WHERE id = $1;

-- name: CreateSession :exec
INSERT INTO user_sessions (id, user_id, token_hash, created_at, expires_at)
VALUES ($1, $2, $3, $4, $5);
