using Mediator;

namespace Shop.Features.Favorites;

public record FavoriteAdded : INotification;

public class AuditFavorite : INotificationHandler<FavoriteAdded>
{
    public ValueTask Handle(FavoriteAdded note, CancellationToken ct)
    {
        return default;
    }
}

public class EmailFavorite : INotificationHandler<FavoriteAdded>
{
    public ValueTask Handle(FavoriteAdded note, CancellationToken ct)
    {
        return default;
    }
}
