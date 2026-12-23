using Mediator;

namespace Shop.Features.Favorites;

public class Add
{
    public record Command(string Slug) : IRequest<Result>;

    public class Handler(Db db)
        : IRequestHandler<Command, Result>
    {
        public async ValueTask<Result> Handle(
            Command message,
            CancellationToken ct
        )
        {
            return await db.Save(message.Slug);
        }
    }
}
