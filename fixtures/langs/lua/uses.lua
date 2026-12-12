local json = require("json")

local function encode(v)
  return json.encode(v)
end

function emit(v)
  print(encode(v))
end
