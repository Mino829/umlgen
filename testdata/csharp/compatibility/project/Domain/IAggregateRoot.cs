namespace Shop.Domain;

public interface IAggregateRoot
{
    int Version { get; }
}
