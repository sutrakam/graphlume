class Store
  macro define_reader(name)
    def {{name.id}}
      if @x
        1
      end
    end
  end

  define_reader(:first)

  def after_macro
    1
  end

  {% if flag?(:linux) %}
    def platform
      "linux"
    end
  {% else %}
    def other_platform
      "other"
    end
  {% end %}

  {% for name in %w(a b) %}
    def {{name.id}}_generated
      1
    end
  {% end %}

  private macro short; end

  @count : Int32 = 0

  def self.build(n)
    pair = {%w(a b), 1}
    limit = {{ env("LIMIT") || 10 }}
    def nested_never
    end
    new
  end

  def last_method
    # macro commented
    "macro quoted"
  end
end

lib LibC
  fun puts(x : UInt8*) : Int32
end

macro top_level(x)
  class {{x}}
  end
end

def after_everything
end
