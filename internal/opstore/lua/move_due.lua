local clock = redis.call('TIME')
local now = clock[1] * 1000 + math.floor(clock[2] / 1000)
local ids = redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', now, 'LIMIT', 0, ARGV[2])
for _, id in ipairs(ids) do
    local key = ARGV[1] .. 'op:' .. id
    local current = redis.call('HMGET', key, 'state', 'version', 'job_id')
    if current[1] == 'UNKNOWN' and not current[3] then
        local job = redis.call('XADD', KEYS[2], '*', 'id', id, 'version', current[2])
        redis.call('HSET', key, 'job_id', job)
    end
    redis.call('ZREM', KEYS[1], id)
end
return #ids
