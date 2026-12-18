namespace Shop.Features.Net;

// Not a mediator: Send on a socket client must not reach a request handler.
public class Uplink(SocketClient client)
{
    public Task Push(string slug) =>
        client.Send(new Add.Command(slug));
}
