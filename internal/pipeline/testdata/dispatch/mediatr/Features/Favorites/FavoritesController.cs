using Mediator;

namespace Shop.Features.Favorites;

public class FavoritesController(IMediator mediator) : Controller
{
    public ValueTask<Result> FavoriteAdd(string slug, CancellationToken ct) =>
        mediator.Send(new Add.Command(slug), ct);

    public ValueTask<Result> FavoriteFromBody(Add.Command command, CancellationToken ct) =>
        mediator.Send(command, ct);

    public Task Announce(CancellationToken ct) =>
        mediator.Publish(new FavoriteAdded(), ct);
}
