using Shop.Domain;
using Repository = Shop.Application.Ports.IOrderRepository;
using static Shop.Application.Ports.Events;

namespace Shop.Application;

public sealed class OrderService(Repository repository) : IOrderService
{
    private readonly List<OrderPlaced> _published = [];

    public async Task PlaceAsync(Order order)
    {
        _published.Add(new OrderPlaced(order, DateTimeOffset.UtcNow));
        await Task.CompletedTask;
    }

    public Task<Order?> FindAsync(Guid id) => repository.FindAsync(id);
}
