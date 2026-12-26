// Objects built with names, and member functions defined outside their class.
#define DHTPIN 2
#define DHTTYPE 22

DHT dht(DHTPIN, DHTTYPE);
Led led(DHTPIN);
String join(String);
Motor build(Motor);
uint_t width(uint8_t);
Fan spare(DHTPIN);

class Motor {
 public:
  Motor(int p);
  void on();
#ifdef FAST
  void turbo();
  int gear;
#endif
};

Motor::Motor(int p) {}
void Motor::on() { stop(); }
Fan spare(int DHTPIN) {}

#if BOARD == 1
#if FAST
#ifdef TRACE
int depth = 3;
#endif
#endif
#endif

void stop() {
  Servo local(DHTPIN);
  static const int hidden = 1;
}
