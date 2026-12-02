namespace Shop.Domain;

public abstract class Entity
{
    public Guid Id { get; init; }

    protected abstract bool Validate();
}
