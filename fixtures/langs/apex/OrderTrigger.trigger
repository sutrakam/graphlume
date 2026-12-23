trigger OrderTrigger on Order__c (before insert) {
    OrderService.check(Trigger.new);
}
