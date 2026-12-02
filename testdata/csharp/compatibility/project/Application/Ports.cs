using Shop.Domain;

namespace Shop.Application.Ports
{
    public interface IRepository<T> where T : Entity
    {
        Task<T?> FindAsync(Guid id, CancellationToken cancellationToken = default);
        IAsyncEnumerable<T> ListAsync();
    }

    public interface IOrderRepository : IRepository<Order>
    {
    }

    public static class Events
    {
        public sealed record OrderPlaced(Order Order, DateTimeOffset At);
    }
}

namespace Shop.Application
{
    public interface IOrderService
    {
        Task PlaceAsync(Order order);
    }
}
