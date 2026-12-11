local clock = redis.call('TIME')
local now = clock[1] * 1000 + math.floor(clock[2] / 1000)
local operations = KEYS[5]
local expiry = operations .. ':expiry'
local marker = operations .. ':indexed'
local indexCursor = redis.call('GET', marker)
if indexCursor ~= 'done' then
    -- Upgrade existing namespaces incrementally. New writes maintain the indexes themselves.
    local batch = redis.call('ZSCAN', operations, indexCursor or '0', 'COUNT', 128)
    for i = 1, #batch[2], 2 do
        local id = batch[2][i]
        local key = ARGV[1] .. 'op:' .. id
        local fields = redis.call('HMGET', key, 'route', 'state')
        if not fields[1] then
            redis.call('ZREM', operations, id)
        else
            local routeIndex = operations .. ':route:' .. fields[1]
            local created = batch[2][i + 1]
            redis.call('ZADD', operations .. ':state:' .. fields[2], created, id)
            redis.call('ZADD', routeIndex, created, id)
            redis.call('ZADD', routeIndex .. ':' .. fields[2], created, id)
            local ttl = redis.call('PTTL', key)
            if ttl >= 0 then
                redis.call('ZADD', expiry, now + ttl, fields[1] .. ':' .. id)
            end
        end
    end
    if batch[1] == '0' then
        redis.call('SET', marker, 'done')
    else
        redis.call('SET', marker, batch[1])
    end
end
for _, member in ipairs(redis.call('ZRANGEBYSCORE', expiry, '-inf', now, 'LIMIT', 0, 128)) do
    local route, id = string.match(member, '^([^:]+):(.+)$')
    local ttl = redis.call('PTTL', ARGV[1] .. 'op:' .. id)
    if ttl == -2 then
        redis.call('ZREM', operations, id)
        local routeIndex = operations .. ':route:' .. route
        redis.call('ZREM', routeIndex, id)
        for _, state in ipairs({'INFLIGHT', 'UNKNOWN', 'CONFIRMED', 'FAILED', 'UNRESOLVED'}) do
            redis.call('ZREM', operations .. ':state:' .. state, id)
            redis.call('ZREM', routeIndex .. ':' .. state, id)
        end
    end
    if ttl >= 0 then
        redis.call('ZADD', expiry, now + math.max(ttl, 1), member)
    else
        redis.call('ZREM', expiry, member)
    end
end
if redis.call('XLEN', KEYS[6]) > 100000 then
    redis.call('XTRIM', KEYS[6], 'MAXLEN', '~', 100000, 'LIMIT', 10000)
end
if redis.call('XLEN', KEYS[7]) > 10000 then
    redis.call('XTRIM', KEYS[7], 'MAXLEN', '~', 10000, 'LIMIT', 10000)
end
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
