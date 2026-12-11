local clock = redis.call('TIME')
local now = clock[1] * 1000 + math.floor(clock[2] / 1000)
local expired = redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', now, 'LIMIT', 0, 128)
local cursor = redis.call('SSCAN', KEYS[2], ARGV[2], 'COUNT', 128)
for _, id in ipairs(cursor[2]) do
    local key = ARGV[1] .. 'op:' .. id
    local current = redis.call('HMGET', key, 'state', 'job_id', 'due_ms')
    if current[1] ~= 'UNKNOWN' then
        redis.call('SREM', KEYS[2], id)
    elseif ARGV[3] ~= 'skip' and not redis.call('ZSCORE', KEYS[3], id) then
        if not current[2] or #redis.call('XRANGE', KEYS[4], current[2], current[2], 'COUNT', 1) == 0 then
            redis.call('HDEL', key, 'job_id')
            redis.call('ZADD', KEYS[3], current[3], id)
        end
    end
end
table.insert(expired, 1, cursor[1])
return expired
