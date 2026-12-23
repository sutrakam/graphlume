from django.db import models


class Article(models.Model):
    sku = models.CharField(max_length=20)

    class Meta:
        db_table = "shop_items"
