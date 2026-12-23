require 'json'

def encode(value)
  JSON.generate(value)
end

def emit(value)
  puts encode(value)
end
