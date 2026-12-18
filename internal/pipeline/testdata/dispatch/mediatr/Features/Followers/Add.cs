using Mediator;

namespace Shop.Features.Followers;

public class Add
{
    public record Command(string Username) : IRequest<Result>;

    public class Handler(Db db) : IRequestHandler<Command, Result>
    {
        public async ValueTask<Result> Handle(Command message, CancellationToken ct)
        {
            return await db.Follow(message.Username);
        }
    }
}
