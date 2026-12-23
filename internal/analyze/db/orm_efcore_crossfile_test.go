package db

import "testing"

// LINQ and Add/Remove on a DbSet of a context declared in another file are
// staged by the property's name, for the registry to bind to the context that
// declares it; a receiver not named like a context is not read.
func TestORMEFCoreDbSetOfAnotherFile(t *testing.T) {
	src := `using Microsoft.EntityFrameworkCore;

public class QueryHandler
{
    public async Task Handle(Command message)
    {
        var article = await context.Articles.FirstOrDefaultAsync(x => x.Slug == message.Slug);
        await context.ArticleFavorites.AddAsync(favorite);
        var rows = await db.Todos.Where(t => t.Id == id)
            .ExecuteDeleteAsync();
        order.Items.Where(i => i.Open).ToList();
    }
}
`
	checkSummary(t, "src/Features/Favorites/Add.cs", src, []string{
		"7 efcore.FirstOrDefaultAsync READ @entity:?:articles certain",
		"8 efcore.AddAsync WRITE @entity:?:articlefavorites certain",
		"9 efcore.ExecuteDeleteAsync WRITE @entity:?:todos certain",
	})
}
