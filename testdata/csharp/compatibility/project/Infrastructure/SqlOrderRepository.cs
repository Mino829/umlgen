using Microsoft.Extensions.Logging;
using Shop.Application.Ports;

namespace Shop.Infrastructure;

// DbRepository is not declared in the analysed sources, so whether it is a
// base class or an interface stays undecided. Order resolves only through the
// global using directive of GlobalUsings.cs, which applies to the whole project.
internal sealed class SqlOrderRepository : DbRepository, IOrderRepository
{
    private readonly ILogger<SqlOrderRepository> _logger;

    public SqlOrderRepository(ILogger<SqlOrderRepository> logger) => _logger = logger;

    public Task<Order?> FindAsync(Guid id, CancellationToken cancellationToken = default) => Task.FromResult<Order?>(null);

    public async IAsyncEnumerable<Order> ListAsync()
    {
        await Task.CompletedTask;
        yield break;
    }
}
