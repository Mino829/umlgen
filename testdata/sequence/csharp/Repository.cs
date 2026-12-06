namespace Shop;

public interface IRepository
{
    void Save(Order order);
}

public class SqlRepository : IRepository
{
    public void Save(Order order) { Stored(); }
    private void Stored() { }
}

public class MemoryRepository : IRepository
{
    public void Save(Order order) { }
}
