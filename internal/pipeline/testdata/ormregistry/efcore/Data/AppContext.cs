using Microsoft.EntityFrameworkCore;

namespace App.Data
{
    public class AppContext : DbContext
    {
        public DbSet<Article> Articles { get; set; }
        public DbSet<Tag> Tags => Set<Tag>();
    }

    public static class ArticleExtensions
    {
        public static int Total(this DbSet<Article> articles)
        {
            return 0;
        }
    }
}
