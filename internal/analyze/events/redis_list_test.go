package events

import "testing"

// A Redis list is a queue when one program pushes and another pops: the
// voting sample's Python front end does `redis.rpush('votes', data)` and its
// C# worker `redis.ListLeftPopAsync("votes")`. Neither was an event site.
func TestRedisListIsAQueue(t *testing.T) {
	cases := []struct {
		path, src, topic string
		dir              Direction
	}{
		{"vote/app.py", "from redis import Redis\ndef vote():\n    redis.rpush('votes', data)\n", "votes", DirectionPublish},
		{"worker/Program.cs", "using StackExchange.Redis;\nclass P {\n void Run() {\n  string json = redis.ListLeftPopAsync(\"votes\").Result;\n }\n}\n", "votes", DirectionConsume},
		{"w.go", "package w\nimport \"github.com/redis/go-redis/v9\"\nfunc run() {\n\tr, _ := rdb.BLPop(ctx, 0, \"jobs\").Result()\n}\n", "jobs", DirectionConsume},
		{"w.js", "const Redis = require('ioredis')\nasync function push() {\n  await redis.lpush('jobs', payload)\n}\n", "jobs", DirectionPublish},
		{"w.py", "import redis\ndef work():\n    item = r.brpop(['jobs'], timeout=5)\n", "jobs", DirectionConsume},
	}
	for _, c := range cases {
		found := false
		for _, b := range Extract(c.path, []byte(c.src)) {
			if b.Broker == BrokerRedis && b.Topic == c.topic && b.Direction == c.dir {
				found = true
				if b.Confidence != "high" {
					t.Errorf("%s: a literal key is high, got %s", c.path, b.Confidence)
				}
			}
		}
		if !found {
			t.Errorf("%s: no redis %s of %q", c.path, c.dir, c.topic)
		}
	}
}

// A push or pop is a queue operation only in a file that uses Redis, and
// only on a literal key.
func TestRedisListNeedsRedisAndALiteralKey(t *testing.T) {
	for _, src := range []string{
		"def f(stack):\n    stack.rpush('votes', 1)\n",     // no redis in the file
		"import redis\ndef f(key):\n    r.rpush(key, 1)\n", // key is a variable
		"import redis\ndef f(xs):\n    xs.pop('votes')\n",  // a dict pop
	} {
		for _, b := range Extract("a.py", []byte(src)) {
			if b.Broker == BrokerRedis {
				t.Errorf("unexpected redis binding %+v in %q", b, src)
			}
		}
	}
}
