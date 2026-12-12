function result = stats(values)
    import shop.util.*
    result.mean = average(values);
    result.spread = spread(values);
end

function m = average(values)
    m = sum(values) / numel(values);
end

function s = spread(values)
    s = max(values) - min(values);
end
