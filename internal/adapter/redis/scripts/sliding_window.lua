-- sliding_window.lua
-- Atomic sliding window rate limiter using Redis Hashes.
-- Uses a weighted average of previous and current window counts.
--
-- KEYS[1] = rate limit key (e.g., "rl:{descriptor}:{key}")
-- ARGV[1] = limit (max tokens per window)
-- ARGV[2] = window size in milliseconds
-- ARGV[3] = current timestamp in milliseconds
-- ARGV[4] = tokens requested
--
-- Returns: {allowed (0/1), remaining_tokens, reset_time_ms}

local key = KEYS[1]
local limit = tonumber(ARGV[1])
local window_ms = tonumber(ARGV[2])
local now_ms = tonumber(ARGV[3])
local tokens = tonumber(ARGV[4])

-- Calculate current and previous window boundaries
local current_window = math.floor(now_ms / window_ms) * window_ms
local previous_window = current_window - window_ms

-- Calculate how far we are into the current window (0.0 to 1.0)
local elapsed_ratio = (now_ms - current_window) / window_ms

-- Field names for the hash
local current_field = tostring(current_window)
local previous_field = tostring(previous_window)

-- Get counts from both windows
local current_count = tonumber(redis.call('HGET', key, current_field) or '0')
local previous_count = tonumber(redis.call('HGET', key, previous_field) or '0')

-- Weighted sliding window calculation:
-- weighted_count = previous_count * (1 - elapsed_ratio) + current_count
local weighted_count = previous_count * (1 - elapsed_ratio) + current_count

-- Check if adding requested tokens would exceed the limit
if weighted_count + tokens > limit then
    -- Denied: calculate remaining and reset time
    local remaining = math.max(0, math.floor(limit - weighted_count))
    local reset_time = current_window + window_ms
    return {0, remaining, reset_time}
end

-- Allowed: increment the current window counter
redis.call('HINCRBY', key, current_field, tokens)

-- Clean up old window data (anything older than the previous window)
local all_fields = redis.call('HKEYS', key)
for _, field in ipairs(all_fields) do
    local field_ts = tonumber(field)
    if field_ts and field_ts < previous_window then
        redis.call('HDEL', key, field)
    end
end

-- Set key expiry to 2 * window to ensure cleanup
redis.call('PEXPIRE', key, window_ms * 2)

-- Calculate remaining tokens after this request
local new_weighted = previous_count * (1 - elapsed_ratio) + current_count + tokens
local remaining = math.max(0, math.floor(limit - new_weighted))
local reset_time = current_window + window_ms

return {1, remaining, reset_time}
