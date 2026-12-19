using Mediator;

namespace Shop.Features.Followers;

public class FollowersController(IMediator mediator) : Controller
{
    public ValueTask<Result> Follow(string username, CancellationToken ct) =>
        mediator.Send(new Add.Command(username), ct);
}
