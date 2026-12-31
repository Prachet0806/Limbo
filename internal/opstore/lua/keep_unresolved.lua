for i = 2, #ARGV do
    local key = ARGV[1] .. 'op:' .. ARGV[i]
    local current = redis.call('HMGET', key, 'state', 'route', 'binding')
    if current[1] == 'UNRESOLVED' and redis.call('PTTL', key) >= 0 then
        redis.call('PERSIST', key)
        redis.call('PERSIST', key .. ':history')
        redis.call('PERSIST', current[3])
        redis.call('ZREM', KEYS[1], current[2] .. ':' .. ARGV[i])
    end
end
