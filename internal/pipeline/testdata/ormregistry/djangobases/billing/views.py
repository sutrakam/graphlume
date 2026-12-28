from shop.models import Customer, Order, Settings
from .models import PaidOrder, Refund


def orders(request):
    return Order.objects.all()


def paid(request):
    return PaidOrder.objects.all()


def refunds(request):
    return Refund.objects.all()


def customers(request):
    return Customer.objects.all()


def settings(request):
    return Settings.objects.all()
